"""Cored NodeExecute adapter. Only trusted policy names projects and writable paths.

The agent gets source excerpts and produces literal replacements. No candidate
code runs in this process. Git credentials stay outside the agent and CI worktree.
"""
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import quote, urlsplit


class Denied(Exception):
    pass


def require(condition, reason):
    if not condition:
        raise Denied(reason)


def apply_edits(sources, edits):
    require(isinstance(edits, list) and 0 < len(edits) <= 24, 'empty-or-large-patch')
    updated = sources.copy()
    for edit in edits:
        require(isinstance(edit, dict), 'bad-edit')
        name, old, new = (edit.get(k) for k in ('file', 'old', 'new'))
        require(all(isinstance(x, str) for x in (name, old, new)), 'bad-fields')
        require(name in updated and old.strip() and old != new, 'file-or-edit-not-allowed')
        require(updated[name].count(old) == 1, 'context-not-unique: ' + name)
        require('\x00' not in new and len(new.encode()) < 12000, 'invalid-text')
        updated[name] = updated[name].replace(old, new, 1)
    return {k: v for k, v in updated.items() if v != sources[k]}


def verify_build(receipt, project, ref, sha, job):
    build = receipt.get('build') or {}
    require(receipt.get('verified') is True and build.get('status') == 'SUCCESSFUL'
            and build.get('projectId') == project and build.get('refName') == 'refs/heads/' + ref
            and build.get('commitHash') == sha and build.get('jobName') == job
            and int(build.get('number', 0)) > 0, 'build-not-verified')


def resolve(task, policy):
    """Select exactly one configured project, then authenticate its event as usual."""
    if 'projects' not in policy:
        return policy, selected(task, policy)
    trigger = task.get('trigger', {})
    if trigger.get('type') == 'BugRepairRequested':
        candidates = [p for p in policy['projects'] if p.get('workload') == trigger.get('involved')]
    else:
        key = trigger.get('note', '').partition('\n')[2].strip().split('\n')[0]
        candidates = [p for p in policy['projects'] if key in p.get('plans', {})]
    require(len(candidates) == 1, 'no-unique-project')
    config = candidates[0]
    return config, selected(task, config)


def selected(task, config):
    trigger = task.get('trigger', {})
    require(task['run'] > 0 and task['workflow'] == config['workflow'], 'wrong-workflow')
    if trigger.get('type') == 'BugRepairRequested':
        note = json.loads(trigger['note'])
        require(trigger.get('source') == 'connector' and trigger.get('id')
                and trigger.get('involved') == config['workload']
                and note.get('category') == 'bug' and not note.get('blocked')
                and note['workflow'] == 'workflows/' + config['parent']
                and note['eventType'] == trigger['type']
                and re.fullmatch('[a-f0-9]{32}', note['id'])
                and trigger.get('dedupKey') == 'inner-devops:' + note['id']
                and note['repository']['ref'] == 'onedev:project:' + str(config['project'])
                and note['repository']['url'] == config['server'] + '/' + config['repository'],
                'unauthorized-incident')
        reason = note['group']['fields']['reason']
        plan = config['incidents'].get(reason)
        require(plan, 'unmapped-incident')
        return dict(plan, request=reason, case=note['id'])
    require(trigger.get('type') == 'ChatTaskSubmitted' and trigger.get('source') == 'system'
            and trigger.get('id') and trigger.get('involved', '').startswith('Session/cored/'),
            'missing-task-event')
    header, _, body = trigger['note'].partition('\n')
    key = body.strip().split('\n')[0]
    plan = config['plans'].get(key)
    require(plan and header.startswith('routeRecord: title='), 'no-matching-project-plan')
    require(trigger['involved'] == 'Session/cored/' + plan['session'], 'different-session')
    require(trigger['dedupKey'] == 'chattask:' + plan['session'] + ':' +
            hashlib.sha256(body.strip().encode()).hexdigest()[:8], 'task-body-mismatch')
    return dict(plan, request=body.strip())


class Project:
    def __init__(self, root, config, token):
        self.root, self.config, self.token = root, config, token.strip()
        u = urlsplit(config['server'])
        name = config['repository']
        require(u.scheme == 'https' and not u.path and not u.username and u.hostname and
                re.fullmatch(r'[a-zA-Z0-9_.-]+(?:/[a-zA-Z0-9_.-]+)+', name)
                and '..' not in name and self.token, 'invalid-binding')
        self.url = config['server'] + '/' + name + '.git'
        self.env = dict(PATH=os.environ['PATH'], HOME=str(root), GIT_CONFIG_NOSYSTEM='1',
                        GIT_TERMINAL_PROMPT='0', LC_ALL='C.UTF-8')
        self.credentials = root / 'credentials'
        self.credentials.touch(mode=0o600)
        self.credentials.write_text('https://oauth2:' + quote(self.token, safe='') +
                                    '@' + u.netloc + '/' + name + '.git\n')
        self.git('init', '--bare', '-q')
        obj = self.call('onedev-project-get', id=config['project'])
        require(obj['id'] == config['project'] and obj['path'] == name, 'wrong-project')

    def git(self, *args, text=None):
        result = subprocess.run(['git', '-c', 'credential.helper=store --file=' + str(self.credentials),
                                 '-c', 'credential.useHttpPath=true', '-c', 'http.followRedirects=false',
                                 '-c', 'user.name=Workflow', '-c', 'user.email=workflow@localhost',
                                 *args], input=text, capture_output=True, text=True,
                                cwd=self.root, env=self.env, timeout=90)
        require(result.returncode == 0, 'git-' + args[0] + '-failed')
        return result.stdout

    def call(self, op, **args):
        payload = dict(op=op, payload=args, runtime=dict(baseURL=self.config['server'], token=self.token))
        p = subprocess.run(['onedev-connector', op, '--payload-file', '-'], capture_output=True,
                           input=json.dumps(payload), text=True, cwd=self.root, timeout=150)
        require(p.returncode == 0, op + '-unavailable')
        data = json.loads(p.stdout)
        require(data.get('ok'), op + '-rejected')
        return data['result']

    def fetch(self, ref):
        self.git('fetch', '--quiet', '--no-tags', '--', self.url, 'refs/heads/' + ref)
        return self.git('rev-parse', 'FETCH_HEAD').strip()

    def sources(self, rev, plan):
        src = {}
        for name in plan['files']:
            require(re.fullmatch(r'[\w./-]+', name) and '..' not in name and not name.startswith(('/', '-')),
                    'bad-path')
            require(self.git('ls-tree', rev, '--', name).startswith('100644 blob '), 'not-plain-file')
            src[name] = self.git('show', rev + ':' + name)
        return src

    def commit(self, base, changes, title):
        require(changes, 'no-change')
        self.git('read-tree', base)
        for name, text in changes.items():
            sha = self.git('hash-object', '-w', '--stdin', text=text).strip()
            self.git('update-index', '--cacheinfo', '100644', sha, name)
        tree = self.git('write-tree').strip()
        self.git('diff', '--check', base, tree)
        return self.git('commit-tree', tree, '-p', base, '-m', title).strip()

    def publish(self, old, sha, branch, job):
        if old != sha:
            self.git('merge-base', '--is-ancestor', old, sha)
            self.git('push', '--quiet', '--', self.url, sha + ':refs/heads/' + branch)
        for _ in range(5):
            receipt = self.call('onedev-build-verify', projectId=self.config['project'],
                                repo=self.config['repository'], refName='refs/heads/' + branch,
                                commitHash=sha, jobName=job, waitSeconds=80)
            if receipt.get('verified') or (receipt.get('build') or {}).get('status') in (
                    'FAILED', 'CANCELLED', 'TIMED_OUT'):
                break
        require(self.fetch(branch) == sha, 'branch-changed')
        return receipt


def compact(value):
    return json.dumps(value, ensure_ascii=False, separators=(',', ':'))


def excerpts(files, plan):
    sources = {}
    for name, spans in plan['files'].items():
        lines = files[name].splitlines(keepends=True)
        selected_lines = set()
        for span in spans:
            if isinstance(span[0], int):
                start = span[0] - 1
                end = span[1]
            else:
                match = next((n for n, line in enumerate(lines) if span[0] in line), None)
                require(match is not None, 'missing-anchor: ' + name)
                start, end = match - span[1], match + span[2] + 1
            selected_lines.update(range(max(0, start), min(end, len(lines))))
        sources[name] = ''.join(('…\n' if i and i-1 not in selected_lines else '') +
                                lines[i] for i in sorted(selected_lines))
    require(len(compact(sources).encode()) <= 15000, 'excerpts-too-large')
    return sources


def advance(project, task, plan):
    cfg, step = project.config, task['step']
    prefix = cfg.get('branchPrefix', 'agent-bug-run-')
    require(prefix in ('agent-bug-run-', 'agent/bug-run-'), 'unsupported-branch')
    branch = prefix + str(task['run'])
    verify, release = cfg['verifyJob'], cfg['releaseJob']
    stage = cfg.get('stageJob', release)
    require(all(isinstance(job, str) and job.strip() for job in (verify, stage, release)),
            'missing-job')
    base = project.fetch('master')
    binding = dict(eventId=task['trigger']['id'], projectId=cfg['project'], repo=cfg['repository'],
                   branch=branch, base=base, title=plan['title'], goal=plan['goal'],
                   server=cfg['server'], verifyJob=verify, stageJob=stage, releaseJob=release,
                   request=plan['request'], policy=hashlib.sha256(compact(plan).encode()).hexdigest())
    if step == 'prepare':
        sources = excerpts(project.sources(base, plan), plan)
        require(project.fetch('test') == base, 'test-has-independent-changes')
        return dict(decision='agent-ready', planItem=binding,
                    result=dict(head=base, attempt=1, sources=sources))
    require(task['planItem'] == binding, 'baseline-or-binding-changed')
    state = task['result']
    attempt, head = state['attempt'], state['head']
    require(1 <= attempt <= 3 and re.fullmatch('[a-f0-9]{40}', head), 'invalid-attempt')
    if head != base:
        require(project.fetch(branch) == head, 'candidate-moved')
        project.git('merge-base', '--is-ancestor', base, head)
    if step in ('stage', 'promote'):
        require(head != base, 'unchanged')
        verify_build(state, cfg['project'], branch, head, verify)
        ref = 'test' if step == 'stage' else 'master'
        if step == 'promote':
            verify_build(state['test'], cfg['project'], 'test', head, stage)
            require(project.fetch('test') == head, 'test-moved')
        require(project.fetch(ref) == base, 'target-moved')
        job = stage if step == 'stage' else release
        receipt = project.publish(base, head, ref, job)
        verify_build(receipt, cfg['project'], ref, head, job)
        state[ref] = receipt
        return dict(decision='deployed', result=state)
    require(step in ('verify', 'feedback'), 'unknown-action')
    files = project.sources(head, plan)

    def feedback(error):
        if attempt >= 3:
            return dict(decision='blocked', result=dict(reason=error, head=head, attempt=attempt))
        return dict(decision='retry', result=dict(head=head, attempt=attempt+1,
                                                   diagnostics=error, sources=excerpts(files, plan)))

    if step == 'feedback':
        return feedback('development-or-review-blocked: see previousRound')
    require(project.fetch('test') == base, 'test-moved')
    try:
        changes = apply_edits(files, task['diff']['edits'])
        if base == head:
            require(all(f in changes for f in plan.get('required', [])), 'required-files-missing')
        sha = project.commit(head, changes, plan['title'] + ' (#' + str(task['run']) + ')')
    except (KeyError, TypeError):
        return feedback('invalid-edits')
    except Denied as err:
        return feedback(str(err))
    receipt = project.publish(head, sha, branch, verify)
    build = receipt.get('build') or {}
    if (build.get('status') == 'FAILED' and build.get('projectId') == cfg['project']
            and build.get('refName') == 'refs/heads/' + branch and build.get('jobName') == verify
            and build.get('commitHash') == sha):
        head = sha
        files.update(changes)
        return feedback('CI failed: ' + verify + ' #' + str(int(build['number'])))
    verify_build(receipt, cfg['project'], branch, sha, verify)
    return dict(decision='verified', result=dict(receipt, head=sha, attempt=attempt, files=list(changes)))


def service_plan(task, policy):
    """Only a trusted service binding selects a server, branch and release worker."""
    service, trigger = task['service'], task['trigger']
    ref = service['ref']
    header, _, body = trigger['note'].partition('\n')
    first, _, request = body.strip().partition('\n')
    require(first.strip().split() in (['提交任务', ref], ['执行任务', ref]) and request.strip(),
            'missing-service-request')
    sid = trigger['involved'].removeprefix('Session/cored/')
    require(sid and trigger['involved'] == 'Session/cored/' + sid
            and trigger['source'] == 'system' and trigger['type'] == 'ChatTaskSubmitted'
            and header.startswith('routeRecord: title=')
            and trigger['dedupKey'] == 'chattask:' + sid + ':' +
            hashlib.sha256(body.strip().encode()).hexdigest()[:8], 'invalid-task-binding')
    candidates = [c for c in policy.get('services', []) if c['ref'] == ref
                  and c['workflow'] == task['workflow']]
    require(len(candidates) == 1, 'no-unique-service-binding')
    cfg = candidates[0]
    require(len(service['docs']) == 4 and all(service['docs'].values()), 'incomplete-design')
    require(any((c.get('connector'), c.get('repo'), c.get('branch')) ==
                (cfg['connector'], cfg['repository'], cfg['branch'])
                for c in service['codeRefs']), 'unmatched-codeRefs')
    require(all(cfg.get(k) for k in ('runner', 'verify', 'release', 'branch')),
            'missing-delivery-contract')
    require(re.fullmatch(r'[\w./-]+', cfg['branch']) and '..' not in cfg['branch']
            and not cfg['branch'].startswith(('/', '-')), 'invalid-base')
    return cfg, dict(service=ref, session=sid, docs=service['docs'], request=body.strip(),
                     repo=cfg['repository'], project=cfg['project'], branch=cfg['branch'],
                     runner=cfg['runner'], verify=cfg['verify'], release=cfg['release'])


def freeze(data):
    return hashlib.sha256(json.dumps(data, sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def design_evidence(service, cfg, project, base):
    readings = service.get('readings', {})
    require(set(readings) == {'Goal','Desc','ImplDoc','VerifyDoc'} and
            {v['ref'] for v in readings.values()} == set(service['docs']) and
            all(v.get('body', '').strip() for v in readings.values()), 'missing-design-context')
    paths = {}
    for ref in service['codeRefs']:
        if (ref.get('connector'),ref.get('repo'),ref.get('branch')) != (
                cfg['connector'],cfg['repository'],cfg['branch']):
            continue
        path = ref.get('path', '.')
        require(re.fullmatch(r'[\w./-]+', path) and '..' not in path and
                not path.startswith(('/', '-')), 'bad-code-ref')
        if path == '.':
            paths[path] = base
        else:
            item = project.git('ls-tree', base, '--', path.rstrip('/'))
            entry = re.fullmatch(r'(?:100644|100755|040000) (?:blob|tree) ([a-f0-9]{40})\t([^\n]+)\n?',item)
            require(entry and entry.group(2)==path.rstrip('/'), 'missing-code-ref')
            paths[path] = entry.group(1)
    require(paths, 'missing-code-ref')
    return dict(readings=readings, codePaths=paths, verifiedEntries=cfg['verify']+[cfg['release']])


def dispatch(task, policy, root, token):
    dry = task.get('dryRun') is True
    require(dry == (task['step'] == 'preflight'), 'wrong-preflight-operation')
    trigger = task['trigger']
    if dry:
        require(task['run'] == 0 and trigger['type'] == 'ChatTaskSubmitted'
                and not trigger.get('id'), 'invalid-preflight')
    else:
        require(task['run'] > 0 and trigger.get('id'), 'missing-event')
    if task.get('service'):
        require(dry or task['step'] == 'prepare', 'unexpected-service-action')
        cfg, plan = service_plan(task, policy)
        project = Project(root, cfg, token)
        base = project.fetch(cfg['branch'])
        for file in cfg['verify'] + [cfg['release']]:
            require(re.fullmatch(r'[\w./-]+', file) and '..' not in file and
                    re.match(r'100(644|755) blob ', project.git('ls-tree', base, '--', file)),
                    'missing-verify-or-release-file')
        evidence = design_evidence(task['service'], cfg, project, base)
        stamp = freeze([task['service'], cfg, plan['request'], base, plan['session']])
        result = dict(service=plan['service'], preflight=stamp, **evidence)
        require(len(compact(result).encode()) <= 15 << 10, 'design-context-too-long')
        if dry:
            return dict(decision='ready', stamp=stamp,
                        base=base, repo=plan["repo"], branch=plan["branch"],
                        summary=f"{plan['service']} · {plan['repo']}@{base[:12]} · 四份设计及验证、发布入口已核对 · {plan['runner']} 待审批")
        require(trigger['note'].partition('\n')[0].endswith(' preflight=' + stamp),
                'preflight-changed')
        plan.update(base=base, preflight=stamp, eventId=trigger['id'])
        require(len(compact(plan).encode()) <= 16 << 10, 'request-too-long')
        return dict(decision='approval-required', planItem=plan,
                    result=result)
    # Compatibility for existing CI policies. A dry run may only read the
    # base/test trees, validate the plan and return a digest, never publish.
    probe = dict(task, step='prepare', run=1, trigger=dict(trigger, id='preflight')) if dry else task
    cfg, plan = resolve(probe, policy)
    result = advance(Project(root, cfg, token), probe, plan)
    if probe['step'] == 'prepare' and trigger['type'] == 'ChatTaskSubmitted':
        stamp = freeze([cfg, plan, result['planItem']['base']])
        if dry:
            return dict(decision='ready', stamp=stamp, summary='已核对项目计划、分支、源码和 CI 入口')
        header = trigger['note'].partition('\n')[0]
        if ' preflight=' in header:
            require(header.endswith(' preflight=' + stamp), 'preflight-changed')
    return result


def main():
    try:
        config = json.loads(os.environ.pop('PROJECT_TASK_POLICY'))
        task = json.load(sys.stdin)
        with tempfile.TemporaryDirectory() as folder:
            token = Path(task['credentialFiles']['oneDevToken']).read_text()
            output = dispatch(task, config, Path(folder), token)
    except Denied as err:
        output = dict(decision='blocked', reason=str(err) if isinstance(err, Denied) else type(err).__name__, result=dict(reason=str(err)), planItem=dict(reason=str(err)))
    except (KeyError, ValueError, TypeError, OSError, subprocess.SubprocessError) as err:
        reason = 'invalid-input-or-runtime: ' + type(err).__name__
        output = dict(decision='blocked', reason=str(err) if isinstance(err, Denied) else type(err).__name__, result=dict(reason=reason), planItem=dict(reason=reason))
    print(compact(output))


if __name__ == '__main__':
    main()
