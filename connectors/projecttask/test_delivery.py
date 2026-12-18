import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from delivery import Denied, Project, advance, apply_edits, resolve, selected, verify_build


class ProjectTaskTest(unittest.TestCase):
    def test_binding(self):
        cfg = dict(workflow='w', plans={'task': dict(session='s')})
        body = 'task\nrequest'
        trigger = dict(id='e', source='system', type='ChatTaskSubmitted',
                       involved='Session/cored/s', note='routeRecord: title=task\n' + body,
                       dedupKey='chattask:s:' + hashlib.sha256(body.encode()).hexdigest()[:8])
        task = dict(run=1, workflow='w', trigger=trigger)
        self.assertEqual(selected(task, cfg)['request'], body)
        other = dict(workflow='w', plans={'other': dict(session='s')})
        self.assertEqual(resolve(task, cfg), resolve(task, dict(projects=[other, cfg])))
        for projects in ([cfg, cfg], [other], [dict(cfg, plans={'task': dict(session='x')})]):
            with self.assertRaises(Denied):
                resolve(task, dict(projects=projects))
        for key, value in [('source', 'human'), ('involved', 'Session/cored/x'),
                           ('note', trigger['note']+'!'), ('dedupKey', '')]:
            with self.assertRaises(Denied):
                selected(dict(task, trigger=dict(trigger, **{key: value})), cfg)

    def test_incident_policy(self):
        note = dict(category='bug', id='f'*32, workflow='workflows/repair', eventType='BugRepairRequested',
                    repository=dict(ref='onedev:project:7', url='https://example.org/demo/app'),
                    group=dict(fields=dict(reason='data-error')))
        trigger = dict(type=note['eventType'], id='evt-one', source='connector', involved='Deployment/test/app',
                       dedupKey='inner-devops:' + note['id'], note=json.dumps(note))
        cfg = dict(workflow='child', parent='repair', server='https://example.org', repository='demo/app',
                   project=7, workload=trigger['involved'], incidents={'data-error': dict(title='app')})
        task = dict(run=2, workflow='child', trigger=trigger)
        self.assertEqual(selected(task, cfg)['case'], note['id'])
        other = dict(cfg, workload='Deployment/test/b', project=8)
        self.assertEqual(resolve(task, dict(projects=[other, cfg]))[0]['project'], 7)
        with self.assertRaises(Denied):
            resolve(dict(task, trigger=dict(trigger, involved=other['workload'])), dict(projects=[cfg, other]))
        for field, value in [('dedupKey', 'bad'), ('type', 'Other'), ('involved', 'Deployment/test/x'),
                             ('source', 'human'), ('note', json.dumps(dict(note, blocked=True)))]:
            with self.assertRaises(Denied):
                selected(dict(task, trigger=dict(trigger, **{field: value})), cfg)

    def test_literal_only(self):
        for key, old in [('b', 'x'), ('a', 'x'), ('a', ''), ('../a', 'xx')]:
            with self.assertRaises(Denied):
                apply_edits({'a': 'xx'}, [dict(file=key, old=old, new='z')])

    def test_wrong_commit(self):
        r = dict(verified=True, build=dict(projectId=1, refName='refs/heads/b',
                                          commitHash='a', status='SUCCESSFUL', number=1, jobName='ci'))
        verify_build(r, 1, 'b', 'a', 'ci')
        for args in [(2, 'b', 'a', 'ci'), (1, 'b', 'x', 'ci'), (1, 'a', 'a', 'ci'), (1, 'b', 'a', 'x')]:
            with self.assertRaises(Denied):
                verify_build(r, *args)

    def test_git_and_retry(self):
        self.check_pipeline({}, 'agent-bug-run-3', 'deploy')
        self.check_pipeline(dict(stageJob='stage', branchPrefix='agent/bug-run-'), 'agent/bug-run-3', 'stage')

    def check_pipeline(self, options, branch_name, stage_job):
        with tempfile.TemporaryDirectory() as work, patch.object(Project, 'call', return_value=dict(id=1, path='a/b')):
            cfg = dict(server='https://example.org', project=1, repository='a/b', verifyJob='ci', releaseJob='deploy')
            cfg.update(options)
            p = Project(Path(work), cfg, 'stub')
            tree = p.git('mktree', text='').strip()
            zero = p.git('commit-tree', tree, '-m', 'initial').strip()
            p.git('read-tree', zero)
            oid = p.git('hash-object', '-w', '--stdin', text='old\n').strip()
            p.git('update-index', '--add', '--cacheinfo', '100644', oid, 'a')
            base = p.git('commit-tree', p.git('write-tree').strip(), '-p', zero, '-m', 'a').strip()
            refs = {'master': base, 'test': base}
            p.fetch = refs.get
            task = dict(step='prepare', trigger=dict(id='e'), run=3)
            plan = dict(files={'a': [[1, 2]]}, goal='goal', title='title', request='request')
            task.update(advance(p, task, plan))
            self.assertEqual(task['planItem']['branch'], branch_name)
            with patch.dict(cfg, stageJob='unrelated'):
                with self.assertRaisesRegex(Denied, 'baseline-or-binding-changed'):
                    advance(p, dict(task, step='verify'), plan)
            task.update(step='verify', diff=dict(edits=[dict(file='a', old='bad', new='updated')]))
            self.assertEqual(advance(p, task, plan)['decision'], 'retry')
            task['result']['attempt'] = 3
            self.assertEqual(advance(p, task, plan)['decision'], 'blocked')
            task['result']['attempt'] = 1
            task['diff']['edits'][0]['old'] = 'old'
            def publish(old, sha, branch, job):
                self.assertEqual(job, {branch_name: 'ci', 'test': stage_job, 'master': 'deploy'}[branch])
                refs[branch] = sha
                return dict(verified=True, build=dict(projectId=1, refName='refs/heads/'+branch,
                                                     commitHash=sha, status='SUCCESSFUL', number=1, jobName=job))
            p.publish = publish
            task.update(advance(p, task, plan))
            self.assertEqual(task['decision'], 'verified')
            self.assertEqual(p.git('show', task['result']['head']+':a'), 'updated\n')
            for step in ('stage', 'promote'):
                task['step'] = step
                if step == 'promote':
                    with patch.dict(task['result']['test']['build'], jobName='unrelated'):
                        with self.assertRaisesRegex(Denied, 'build-not-verified'):
                            advance(p, task, plan)
                task.update(advance(p, task, plan))
                self.assertEqual(task['decision'], 'deployed')
            self.assertEqual(refs['test'], refs['master'])
            self.assertNotEqual(refs['master'], base)


if __name__ == '__main__':
    unittest.main()

class HandoffTest(unittest.TestCase):
    def test_verified_service_handoff(self):
        from delivery import dispatch
        for name in ['alpha','beta']:
            ref = f'ServiceInstance/{name}/trial'
            repo = f'team/{name}'
            cfg = dict(ref=ref, project=7, workflow='flow', connector='connector',
                       release='ops/publish', verify=['test.py'], repository=repo,
                       runner='paired', branch='main')
            policy = dict(services=[cfg])
            body = '提交任务 '+ref+'\nrequest'
            trg = dict(source='system', type='ChatTaskSubmitted', involved='Session/cored/chat',
                       dedupKey='chattask:chat:'+hashlib.sha256(body.encode()).hexdigest()[:8],
                       note='routeRecord: title=job\n'+body)
            binding = dict(ref=ref, docs={k:'v1' for k in 'abcd'},
                           codeRefs=[dict(repo=repo,branch='main',connector='connector')])
            binding["readings"] = {k:dict(ref=ref,body="approved") for k,ref in
                zip(("Goal","Desc","ImplDoc","VerifyDoc"),binding["docs"])}
            task = dict(step='preflight', dryRun=True, trigger=trg, workflow='flow', run=0, service=binding)
            with patch('delivery.Project') as cls:
                project = cls.return_value
                project.fetch.return_value = 'a'*40
                project.git.return_value = '100644 blob example'
                preview = dispatch(task,policy,None,'')
                self.assertEqual(preview['decision'],'ready')
                project.publish.assert_not_called()
                with self.assertRaisesRegex(Denied,'no-unique-service-binding'):
                    dispatch(task,dict(services=[cfg,cfg]),None,'')
                task.update(run=3,step='prepare',dryRun=False)
                trg.update(id='ev1',note=trg['note'].replace('\n',' preflight='+preview['stamp']+'\n',1))
                approved = dispatch(task,policy,None,'')
                self.assertEqual(approved['decision'],'approval-required')
                self.assertEqual(approved['planItem']['request'],body)
                self.assertEqual(approved['result']['readings'],binding['readings'])
                self.assertEqual(approved['result']['codePaths']['.'],'a'*40)
                binding["codeRefs"][0]["path"]="missing"
                with self.assertRaisesRegex(Denied,"missing-code-ref"):
                    dispatch(task,policy,None,"")
                del binding["codeRefs"][0]["path"]
                binding["readings"]["Goal"]["body"]="changed"
                with self.assertRaisesRegex(Denied,"preflight-changed"):
                    dispatch(task,policy,None,"")
                binding["readings"]["Goal"]["body"]="approved"
                for change in ['docs','branch']:
                    if change=='docs':
                        binding['docs']['a']='v2'
                    else:
                        binding['docs']['a']='v1'
                        project.fetch.return_value='b'*40
                    with self.assertRaisesRegex(Denied,'preflight-changed'):
                        dispatch(task,policy,None,'')
                project.publish.assert_not_called()
