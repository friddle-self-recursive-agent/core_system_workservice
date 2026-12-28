"""Read-only upstream adapters. Stdin is private. Only counts and enumerated findings leave this process."""
import base64
import collections
from contextvars import ContextVar
import datetime
import concurrent.futures
import gzip
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request

# An explicit namespace set shadows the legacy defaults in this invocation only.
_scope = ContextVar("collector_namespaces", default=None)
NS = {"test": ("test", "dev", "test-dev", "third-test"),
      "pressure": ("pressure", "dev", "test", "test-a", "test-b", "test-dev")}

def namespaces_for(env):
    return _scope.get() if _scope.get() is not None else NS.get(env, ())


ERRORS = (("rabbitmq-access-refused", r"(?is)(?:rabbitmq|amqp).{0,500}403.{0,256}(?:not allowed|access.refused|login was refused)"),
          ("panic", r"(?i)panic:|fatal error:|runtime error:|uncaught exception"),
          ("schema", r"(?i)Data too long for column|SQLSTATE\[22001\]|Error 1406"),
          ("database", r"(?i)deadlock found|too many connections|unknown column|duplicate entry"),
          ("network", r"(?i)connection refused|no such host|context deadline exceeded|i/o timeout|(?:request|connection|read|write|dial|upstream|gateway|operation|client)[. _-]+(?:timed? out|timeout)\b|client\.timeout exceeded|(?:请求|连接|读|写|调用|响应)超时"),
          ("server-error", r"(?i)\b(?:ERROR|FATAL|SEVERE)\b|\bstatus[= :]+5\d\d\b"))
FAILURES = {"CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "OOMKilled"}


def token(s):
    return bool(re.fullmatch(r"[a-z0-9][-a-z0-9.]{0,119}", s or ""))


def allowed(env, ns):
    if _scope.get() is not None:
        return token(ns) and ns in _scope.get()
    return token(ns) and (env == "bi" or ns in NS.get(env, ()))


def classify(text, level=""):
    try:
        msg = json.loads(text) if text.lstrip().startswith("{") else {}
        if isinstance(msg, dict):
            level = str(msg.get("level") or msg.get("severity") or level)
    except ValueError:
        pass
    level = level.upper()
    if level in ("DEBUG", "INFO", "WARN", "WARNING", "TRACE", "NOTICE"):
        return "unclassified"
    if not level and re.match(r"^.{0,38}\b(?:DEBUG|INFO|TRACE|WARN)\b", text):
        return "unclassified"
    for label, pattern in ERRORS:
        if re.search(pattern, text):
            return label
    return "server-error" if level in ("ERROR", "FATAL", "CRITICAL") else "unclassified"


def frame(text):
    m = re.search(r"\b((?:internal|pkg)/(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+\.go:[1-9]\d{0,5})\b", text)
    return m[1][:150] if m else ""


def error_shape(value, depth=0):
    # Only stable diagnostic fields enter the digest. Never export the input,
    # bind values, SQL, credentials, request metadata or the normalized text.
    if depth > 6:
        return None
    if isinstance(value, dict):
        fields = ("msg", "message", "event", "op", "operation", "type", "kind", "code",
                  "exception", "error", "err", "cause", "reason", "errorName", "errorMessage",
                  "error_type", "grpc_code", "status", "statusCode")
        shape = {key: error_shape(value[key], depth + 1) for key in fields if value.get(key) is not None}
        for key in ("code", "status", "statusCode", "grpc_code"):
            if isinstance(value.get(key), str) and re.fullmatch(r"[0-9]{1,5}", value[key]):
                shape[key] = int(value[key])
        return shape or sorted(value.keys())
    if not isinstance(value, (str, int)):
        return None
    if isinstance(value, int):
        return value
    s = value[:4096].casefold()
    s = re.sub(r"\b(?:trace|span|request|correlation|session|user|client|task|job)[_-]?id\b[\"']?\s*[:=]\s*[\"']?[^\s,;\"']+", "#", s)
    s = re.sub(r"\b(?:bearer\s+|(?:token|password|secret|authcode)\s*[:=]\s*)[^\s,;]+", "#", s)
    s = re.sub(r"\b\d{4}-\d\d-\d\d[t ]\d\d:\d\d:\d\d(?:\.\d+)?(?:z|[-+]\d\d:\d\d)?", "#", s)
    s = re.sub(r"\b[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\b|\b[0-9a-f]{12,}\b", "#", s)
    # Preserve HTTP response classes/codes while ignoring request-specific numbers.
    codes = re.findall(r"(?:\bhttp(?:/\d\.\d)?\s+|\bstatus(?:code)?[= :]+)([45]\d\d)\b", s)
    s = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b|0x[0-9a-f]+|\d+(?:\.\d+)?", "#", s)
    return " ".join(s.split()) + "".join(" http-" + code for code in codes)


def fault_site(text, rule):
    site = frame(text)
    if site or rule != "server-error":
        return site
    try:
        obj = json.loads(text) if text.lstrip().startswith("{") else text
    except (ValueError, RecursionError):
        obj = text
    shape = error_shape(obj)
    if isinstance(obj, dict) and isinstance(shape, dict) and isinstance(obj.get("sql"), str):
        # Include statement structure, never bind values or request identifiers.
        sql = re.sub(r"""'(?:''|\\.|[^'\\])*'|"(?:""|\\.|[^"\\])*" """.rstrip(), "?", obj["sql"][:4096])
        sql = re.sub(r"/\*.*?\*/|--[^\n]*", " ", sql, flags=re.S)
        if re.search(r"\b(?:from|into|update|join)\s+", sql, re.I):
            shape["statement"] = " ".join(re.sub(r"\b(?:0x[0-9a-f]+|\d+(?:\.\d+)?)\b", "?", sql.casefold()).split())
    if isinstance(obj, dict) and isinstance(shape, dict) and re.fullmatch(r"5[0-9]{2}", str(obj.get("status"))):
        route = obj.get("route") or obj.get("path")
        if isinstance(route, str) and route.startswith("/"):
            shape["route"] = error_shape(route.split("?", 1)[0])
            shape["method"] = str(obj.get("method", "")).upper()
    # The version prefix distinguishes a fallback identity from a code location.
    payload = json.dumps(shape, ensure_ascii=True, sort_keys=True, separators=(",", ":"))
    return "sig-v1:" + hashlib.sha256(payload.encode()).hexdigest()[:32]


def finding(env, ns, service, rule, count, location="", observed=""):
    if not allowed(env, ns) or not token(service):
        return []
    return [dict(environment=env, namespace=ns, service=service, rule=rule, count=count, frame=location, observedAt=observed)]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kw):
        return None


def request(c, path, body=None):
    basic = base64.b64encode((c["username"] + ":" + c["password"]).encode()).decode()
    req = urllib.request.Request(c["url"] + path, data=body, headers={
        "Authorization": "Basic " + basic, "Content-Type": "application/json", "kbn-xsrf": "true"})
    if c.get("collectorLogTable"):
        req.add_header("Accept-Encoding", "gzip")
    with urllib.request.build_opener(NoRedirect(), urllib.request.ProxyHandler({})).open(req, timeout=15) as resp:
        if resp.headers.get("Content-Encoding", "").lower() == "gzip":
            with gzip.GzipFile(fileobj=resp) as stream:
                # Bound decompressed output as well as the query's sample size.
                limit = 128 * 1024 * 1024
                raw = stream.read(limit + 1)
                if len(raw) > limit:
                    raise ValueError("oversize-response")
                return json.loads(raw)
        return json.load(resp)


def check_product(c):
    # A DNS switch must not forward a Kibana binding to another log product.
    probe = urllib.request.Request(c["url"] + "/")
    try:
        with urllib.request.build_opener(NoRedirect(), urllib.request.ProxyHandler({})).open(probe, timeout=8) as r:
            if b"clickstack" in r.read(4096).lower():
                return False
    except urllib.error.HTTPError as e:
        if e.code not in (301, 302, 401, 403):
            raise
    return True


def elk(env, c):
    if not namespaces_for(env):
        return {"status": "missing-namespace-binding"}, []
    filters = [{"range": {"@timestamp": {"gte": "now-5m", "lt": "now"}}},
               {"terms": {"kubernetes.namespace.keyword": list(namespaces_for(env))}}]
    errors = {"bool": {"should": [
        {"match": {"message": "error fatal panic exception"}},
        {"terms": {"log.level.keyword": ["error", "ERROR", "fatal", "FATAL"]}}],
        "minimum_should_match": 1}}
    query = {"size": 500, "track_total_hits": True, "query": {"bool": {"filter": filters}},
             "post_filter": errors, "_source": ["@timestamp", "message", "log.level", "kubernetes.namespace"],
             "sort": ["_doc"], "aggs": {"namespaces": {"terms": {"field": "kubernetes.namespace.keyword", "size": 20},
                       "aggs": {"services": {"terms": {"field": "_index", "size": 256}}}}}}
    path = "/api/console/proxy?path=*%2F_search%3Fscroll%3D1m&method=POST"
    j = request(c, path, json.dumps(query).encode())
    stats = dict(logs=0, indices=0, errorMatches=0, filtered=0, partial=False)
    findings, totals, groups = [], collections.Counter(), collections.Counter()
    for bucket in j["aggregations"]["namespaces"]["buckets"]:
        stats["partial"] |= bool(bucket["services"].get("sum_other_doc_count"))
        for index in bucket["services"]["buckets"]:
            stats["indices"] += 1
            stats["logs"] += index["doc_count"]
            totals[bucket["key"], index["key"]] += index["doc_count"]
    latest = {}
    scroll = ""
    expected = j["hits"]["total"]["value"]
    try:
        for _ in range(32):
            scroll = j.get("_scroll_id", scroll)
            stats["partial"] |= bool(j.get("timed_out") or j.get("_shards", {}).get("failed"))
            for row in j["hits"]["hits"]:
                src = row["_source"]
                ns = src.get("kubernetes", {}).get("namespace", "")
                if not allowed(env, ns):
                    continue
                stats["errorMatches"] += 1
                text = str(src.get("message", ""))
                log = src.get("log")
                rule = classify(text, log.get("level", "") if isinstance(log, dict) else "")
                if rule == "unclassified":
                    stats["filtered"] += 1
                    continue
                key = (ns, row["_index"], rule, fault_site(text, rule))
                groups[key] += 1
                latest[key] = max(latest.get(key, ""), src.get("@timestamp") or "")
            if stats["errorMatches"] >= expected or not scroll or not j["hits"]["hits"]:
                break
            j = request(c, "/api/console/proxy?path=_search%2Fscroll&method=POST",
                        json.dumps({"scroll": "1m", "scroll_id": scroll}).encode())
    finally:
        if scroll:
            try:
                request(c, "/api/console/proxy?path=_search%2Fscroll&method=DELETE",
                        json.dumps({"scroll_id": [scroll]}).encode())
            except Exception:
                stats["scrollExpiredByTTL"] = True
    stats["partial"] |= stats["errorMatches"] != expected
    for (ns, index, rule, location), n in groups.items():
        service = re.sub(r"-\d{4}\.\d{2}\.\d{2}$", "", index)
        if rule in ("panic", "schema") or (n >= 5 and n * 100 >= totals[ns, index]):
            findings += finding(env, ns, service, rule, n, location, latest[ns, index, rule, location])
    return stats, findings


def grafana(env, c):
    if request(c, "/api/health").get("database") != "ok":
        return {"status": "database-unhealthy"}, []
    sources = [x for x in request(c, "/api/datasources") if x["type"] == "prometheus"]
    selected = sources if len(sources) == 1 else [x for x in sources if x.get("isDefault")]
    if len(selected) != 1:
        return {"status": "ambiguous-datasource"}, []
    uid = selected[0]["uid"]
    url = "/api/datasources/proxy/uid/" + urllib.parse.quote(uid, safe="") + "/api/v1/query?query="
    selector = 'alertstate="firing"'
    def query(expr):
        body = request(c, url + urllib.parse.quote(expr))
        if body.get("status") != "success" or body.get("warnings"):
            raise ValueError("incomplete metric result")
        return body["data"]["result"]
    partial = False
    if "collectorCluster" in c:
        cluster = c["collectorCluster"]
        if cluster != "" and not token(cluster):
            return {"status": "invalid-cluster"}, []
        match = 'cluster="' + cluster + '"'
        selector += ',' + match
        # Distinguish an empty alert set from a missing scrape or kube inventory.
        if not query('up{' + match + '} == 1'):
            return {"status": "cluster-unavailable"}, []
        namespaces = [re.escape(x).replace(chr(92), chr(92)*2) for x in namespaces_for(env) if x != "cluster"]
        if namespaces:
            partial = not query('kube_pod_info{' + match + ',namespace=~"' + "|".join(namespaces) + '"}')
    if not allowed(env, "cluster") and namespaces_for(env):
        ns_match = [re.escape(x).replace(chr(92), chr(92)*2) for x in namespaces_for(env)]
        selector += ',namespace=~"' + "|".join(ns_match) + '"'
    rows = query("ALERTS{" + selector + "}")
    findings = []
    for row in rows:
        labels = row["metric"]
        ns = labels.get("namespace", "cluster" if allowed(env, "cluster") else "")
        if not allowed(env, ns) or ("collectorCluster" in c and labels.get("cluster", "") != c["collectorCluster"]):
            continue
        name = labels.get("alertname", "")
        if name in ("Watchdog", "InfoInhibitor") or not name:
            continue
        service = labels.get("service") or labels.get("deployment") or "cluster"
        # Evaluation timestamps change even for a continuously firing alert.
        # Only an observed resolution followed by a new firing is a new incident.
        findings += finding(env, ns, service, "grafana-" + hashlib.sha256(name.encode()).hexdigest()[:12], 1)
    return dict(firing=len(rows), actionable=len(findings), partial=partial), findings


def read_sample(env, c):
    # The source and destination are operator bindings, never caller arguments.
    url = urllib.parse.urlsplit(c["url"])
    if (url.scheme != "https" or not url.hostname or url.username or url.fragment or url.query
            or not c.get("password") or not c.get("collectorNamespaces")):
        return dict(status="unsupported-log-binding"), []
    req = urllib.request.Request(c["url"], headers={"Authorization": "Bearer " + c["password"]})
    with urllib.request.build_opener(NoRedirect(), urllib.request.ProxyHandler({})).open(req, timeout=20) as resp:
        result = json.loads(resp.read(2 ** 20))
    if (result.get("environment") != env or result.get("source") != c["username"]
            or result.get("namespaces") != c["collectorNamespaces"]):
        return dict(status="provider-mismatch"), []
    stats = result["stats"]
    if stats.get("status") != "ok":
        return dict(status="sample-unavailable"), []
    if not all(type(stats[k]) is int and stats[k] >= 0 for k in ("logs", "sampled")) or not stats["logs"]:
        return dict(status="empty-log-window"), []
    items = []
    for item in result["items"]:
        if (item["environment"] != env or item["namespace"] not in c["collectorNamespaces"]
                or not token(item["service"]) or not token(item["rule"]) or type(item["count"]) is not int
                or item["count"] < 1 or (item["rule"] == "server-error" and not item.get("frame"))
                or not re.fullmatch(r"[A-Za-z0-9_./:-]{0,180}", item.get("frame", ""))):
            return dict(status="unsupported-observation"), []
        items.append({k: item[k] for k in ("environment", "namespace", "service", "rule", "count", "frame", "observedAt")})
    if sum(x["count"] for x in items) > stats["sampled"]:
        return dict(status="unsupported-observation"), []
    return dict(status="ok", logs=stats["logs"], sampled=stats["sampled"], partial=bool(stats.get("partial"))), items


def trace_cancellations(rows, checks, select, where, names, limit):
    """Return offsets supported by complete, scoped evidence, or retain every candidate."""
    _, _, ts, ns, app, level, msg = names
    excluded = set()
    for check in checks:
        if check.get("kind") != "client-cancellation":
            continue
        keys = ("namespace", "service", "traceField", "resourceField", "disconnect",
                "acquired", "released", "completed")
        if not all(isinstance(check.get(k), str) and check[k].strip() for k in keys):
            raise ValueError("incomplete cancellation contract")
        scope, service, trace, resource = (check[k] for k in keys[:4])
        if not token(scope) or not token(service) or not all(
                re.fullmatch(r"[a-zA-Z_]\w{0,63}", field, re.ASCII) for field in (trace, resource)):
            raise ValueError("invalid cancellation scope")
        pending = collections.defaultdict(list)
        for i, row in enumerate(rows):
            if row["app_"] != service or row["ns_"] != scope:
                continue
            event = cancellation_event(row["message_"])
            key = event.get(trace)
            if (isinstance(key, str) and re.fullmatch(r"[0-9a-zA-Z_-]{8,100}", key)
                    and canceled_error(event) and classify(row["message_"], row["level_"]) == "server-error"):
                pending[key].append(i)
        if not pending or len(pending) > 32:
            continue
        ids = ",".join("'" + key + "'" for key in sorted(pending))
        # Limit the correlated read independently. Truncated or failed reads
        # cannot establish cleanup, so retain the original error observations.
        cap = min(10000, limit * 10)
        # Project only the evidence fields from full JSON. Arbitrary trace
        # payloads may exceed the log reader's normal text limit.
        fields = (trace, resource, "msg", "message", "error", "err", "level",
                  "status", "statusCode", "http_status", "code")
        projection = ", ".join(f"leftUTF8(JSONExtractRaw(`{msg}`, '{field}'), 2048) AS f{i}"
                               for i, field in enumerate(fields))
        query = (f"SELECT {projection}, `{level}` AS severity_"
                 + where + f" AND `{ns}` = '{scope}' AND `{app}` = '{service}'"
                 + f" AND JSONExtractString(`{msg}`, '{trace}') IN ({ids})"
                 + f" ORDER BY `{ts}` LIMIT {cap + 1}")
        evidence = select(query)
        if len(evidence) > cap:
            continue
        groups = collections.defaultdict(list)
        for row in evidence:
            event = {field: json.loads(row[f"f{i}"]) for i, field in enumerate(fields)
                     if row[f"f{i}"]}
            key = event.get(trace)
            if not isinstance(key, str) or key not in pending:
                return set()
            groups[key].append((event, row["severity_"]))
        for key, offsets in pending.items():
            if clean_disconnect(groups[key], check, len(offsets)):
                excluded.update(offsets)
    return excluded


def cancellation_event(text):
    try:
        v = json.loads(text)
        return v if isinstance(v, dict) else {}
    except (ValueError, RecursionError):
        return {}


def canceled_error(event):
    err = event.get("error") or event.get("err")
    return isinstance(err, str) and re.fullmatch(r"(?:[^:\n]{1,120}: )?context canceled", err) is not None


def clean_disconnect(events, check, expected):
    acquired, released = collections.Counter(), collections.Counter()
    disconnected = done = False
    errors = 0
    for event, severity in events:
        msg = event.get("msg") or event.get("message") or ""
        if not isinstance(msg, str):
            return False
        level = str(event.get("level") or severity).upper()
        if any(re.fullmatch(r"5\d\d", str(event.get(k))) for k in ("status", "statusCode", "http_status", "code")):
            return False
        if (level in ("CRITICAL", "PANIC", "SEVERE", "FATAL") or
                re.search(r"(?i)\b(?:HTTP(?:/\d\.\d)?\s+5\d\d|panic|deadline exceeded|timed out|server cancel(?:l)?ed)\b", msg)):
            return False
        if level == "ERROR":
            if not canceled_error(event):
                return False
            errors += 1
        if check["disconnect"] in msg:
            disconnected = True
        if check["completed"] in msg and disconnected:
            done = True
        taking, freeing = check["acquired"] in msg, check["released"] in msg
        if taking or freeing:
            name = event.get(check["resourceField"])
            if taking == freeing or not isinstance(name, str) or not name:
                return False
            (acquired if taking else released)[name] += 1
            if released[name] > acquired[name]:
                return False
    return done and bool(acquired) and acquired == released and errors == expected


def http_access(env, select, names, namespaces, selector, mapping, minutes, limit):
    # Use the explicit source identity, never a fallback region or a guessed namespace.
    keys = {"service", "namespaceField", "statusField", "upstreamField"}
    if (not isinstance(mapping, dict) or set(mapping) != keys or not token(mapping["service"])
            or not all(isinstance(mapping[k], str) and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]{0,99}", mapping[k])
                       for k in keys - {"service"})):
        return dict(status="unsupported-http-binding"), []
    db, table, ts, _, app, _, _ = names
    column, predicate = selector
    service = mapping["service"]
    scope = ",".join("'" + ns + "'" for ns in namespaces)
    namespace = f"JSONExtractString(`{column}`,'{mapping['namespaceField']}')"
    upstream = f"JSONExtractString(`{column}`,'{mapping['upstreamField']}')"
    status = f"`{column}`,'{mapping['statusField']}'"
    code = f"greatest(JSONExtractUInt({status}),toUInt64OrZero(JSONExtractString({status})))"
    # Limit distinct buckets, not the number of requests counted in a bucket.
    rows = select(
        f"SELECT {namespace} AS ns_, {code} AS status_, {upstream} AS upstream_, count() AS n_, "
        f"toUnixTimestamp64Milli(toDateTime64(max(`{ts}`),3)) AS at_ FROM `{db}`.`{table}` "
        f"WHERE `{app}` = '{service}' AND {predicate} AND ns_ IN ({scope}) "
        f"AND `{ts}` >= now() - INTERVAL {minutes} MINUTE AND `{ts}` < now() "
        f"AND status_ BETWEEN 500 AND 599 GROUP BY ns_, status_, upstream_ ORDER BY at_ DESC LIMIT {limit+1}")
    findings = []
    for row in rows[:limit]:
        ns, upstream = row["ns_"], row["upstream_"]
        status, count = int(row["status_"]), int(row["n_"])
        if ns not in namespaces or not 500 <= status <= 599 or count < 1:
            return dict(status="invalid-access-result"), []
        target = upstream if token(upstream) else hashlib.sha256(upstream.encode()).hexdigest()[:24]
        loc = f"http-{status}" + (":" + target if upstream else "")
        at = datetime.datetime.fromtimestamp(int(row["at_"])/1000, datetime.timezone.utc).isoformat()
        findings.append(dict(environment=env, namespace=ns, service=service, rule="http-5xx",
                             count=count, frame=loc, observedAt=at))
    return dict(matched=sum(x["count"] for x in findings), partial=len(rows)>limit), findings


def clickhouse(env, c):
    if c.get("transport") == "observations-v1":
        return read_sample(env, c)
    if c.get("transport", "direct") != "direct":
        return dict(status="unsupported-log-binding"), []
    # The binding supplies table/column identifiers. No SQL, URLs, or
    # credentials are accepted from observations or workflow prompts.
    table = c.get("collectorLogTable") or {}
    keys = ("Database", "Table", "Timestamp", "Namespace", "Service", "Level", "Message")
    table = {str(k).lower(): v for k, v in table.items()}
    names = [table.get(k.lower(), "") for k in keys]
    minutes, limit = table.get("minutes"), table.get("maxrows")
    namespaces = list(c.get("collectorNamespaces") or ())
    if (not all(isinstance(v,str) and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]{0,99}", v) for v in names)
            or not namespaces or not all(token(ns) for ns in namespaces)
            or type(minutes) is not int or not 1 <= minutes <= 120
            or type(limit) is not int or not 1 <= limit <= 5000):
        return dict(status="unsupported-log-binding"), []
    db, name, ts, ns, app, level, msg = names
    def select(sql):
        return request(c, "/", (sql + " FORMAT JSON").encode())["data"]
    fields = {x["name"] for x in select(
        f"SELECT name FROM system.columns WHERE database='{db}' AND table='{name}'")}
    if not fields:
        return dict(status="missing-log-table", connected=True), []
    if not set(names[2:]) <= fields:
        return dict(status="unmapped-log-schema", connected=True), []
    scope = ",".join("'" + s + "'" for s in namespaces)
    where = (f" FROM `{db}`.`{name}` WHERE `{ns}` IN ({scope}) AND "
             f"`{ts}` >= now() - INTERVAL {minutes} MINUTE AND `{ts}` < now()")
    services, exclusions = table.get("services", []), table.get("exclude", [])
    if (not isinstance(services, list) or len(services)>512 or not all(isinstance(v, str) and token(v) for v in services)
            or not isinstance(exclusions, list) or len(exclusions)>64
            or not all(isinstance(x, str) and 0 < len(x) <= 256 for x in exclusions)
            or ("http" in table and (services or exclusions))):
        return dict(status="unsupported-log-filter"), []
    if services:
        where += f" AND `{app}` IN (" + ",".join("'" + v + "'" for v in services) + ")"
    if "http" in table and "selector" not in table:
        return dict(status="unsupported-http-binding"), []
    if "selector" in table:
        rule = table["selector"]
        if not isinstance(rule, dict) or set(rule) != {"column", "path", "values"}:
            return dict(status="unsupported-log-selector"), []
        column, path, values = rule["column"], rule["path"], rule["values"]
        def field(key):
            return isinstance(key, str) and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]{0,99}", key)
        if (not field(column) or not isinstance(path, list) or not 1 <= len(path) <= 8
                or not all(field(key) for key in path)
                or not isinstance(values, list) or not 1 <= len(values) <= 512
                or not all(isinstance(v, str) and token(v) for v in values)):
            return dict(status="unsupported-log-selector"), []
        if column not in fields:
            return dict(status="unmapped-log-schema", connected=True), []
        keys_sql = ",".join("'" + key + "'" for key in path)
        values_sql = ",".join("'" + v + "'" for v in values)
        predicate = f"JSONExtractString(`{column}`,{keys_sql}) IN ({values_sql})"
        if "http" in table:
            return http_access(env, select, names, namespaces, (column, predicate), table["http"], minutes, limit)
        where += " AND " + predicate
    # Hold one upper bound across counts and samples, including slow reads.
    count_row = select("SELECT count() AS n, toUnixTimestamp(now()) AS boundary" + where)[0]
    count = int(count_row["n"])
    if count_row.get("boundary"):
        where = where.replace("now()", "toDateTime(%d)" % int(count_row["boundary"]))
    if not count:
        return dict(status="empty-log-window", logs=0), []
    # A blank level is common for access logs. Bound the sample after
    # filtering these rows, so they cannot evict genuine errors.
    missing_level = (f"upper(`{level}`) = '' AND match(`{msg}`, "
                     "'(?i)error|panic|fatal|critical|exception|deadline exceeded|timeout|timed out|超时|connection refused|no such host|deadlock|duplicate entry|status[= :]+5[0-9][0-9]')")
    rows = select(f"SELECT `{ns}` AS ns_, `{app}` AS app_, `{level}` AS level_, "
                  f"leftUTF8(`{msg}`,4096) AS message_, toString(toUnixTimestamp64Milli(toDateTime64(`{ts}`,3))) AS at_"
                  + where + f" AND (upper(`{level}`) IN ('ERROR','FATAL','PANIC','CRITICAL','SEVERE') OR ({missing_level}))"
                  + f" ORDER BY `{ts}` DESC LIMIT {limit + 1}")
    partial = len(rows) > limit
    rows = rows[:limit]
    groups, latest = collections.Counter(), {}
    checks = c.get("collectorChecks") or []
    excluded, unavailable = set(), False
    if not partial and count_row.get("boundary"):
        try:
            excluded = trace_cancellations(rows, checks, select, where, names, limit)
        except Exception:
            # Never lose a real error if the evidence source is unavailable.
            unavailable = True
    for i, row in enumerate(rows):
        if i in excluded:
            continue
        namespace, service = row["ns_"], row["app_"]
        if namespace not in namespaces or not token(service):
            continue
        text = row["message_"]
        rule = classify(text, row["level_"])
        if rule == "unclassified":
            continue
        # Expected rejections must not suppress a simultaneous HTTP failure.
        if rule == "server-error" and any(term.casefold() in text.casefold() for term in exclusions):
            try:
                obj = json.loads(text)
            except (ValueError, RecursionError):
                obj = {}
            if isinstance(obj, dict) and not any(re.fullmatch(r"5[0-9]{2}", str(obj.get(k)))
                                                 for k in ("status", "statusCode", "http_status", "code")):
                continue
        loc = fault_site(text, rule)
        for check in checks:
            if check.get("kind") == "client-cancellation":
                continue
            if (check["namespace"] == namespace and check["service"] == service
                    and rule == check["class"] and re.search(check["pattern"], text)):
                site = re.search(check["site"], text)
                if site:
                    rule, loc = check["rule"], site[0]
                    break
        k = namespace, service, rule, loc
        groups[k] += 1
        latest[k] = max(latest.get(k, 0), int(row["at_"]))
    findings = []
    for (namespace, service, rule, loc), n in groups.items():
        ms = latest[(namespace, service, rule, loc)]
        observed = datetime.datetime.fromtimestamp(ms/1000, datetime.timezone.utc).isoformat()
        findings.append(dict(environment=env, namespace=namespace, service=service, rule=rule,
                             count=n, frame=loc, observedAt=observed))
    stats = dict(logs=count, sampled=len(rows), partial=partial or unavailable)
    if excluded:
        stats["confirmedCancellations"] = len(excluded)
    if unavailable:
        stats["traceEvidenceUnavailable"] = True
    return stats, findings


def kubernetes(env, c):
    ns = c["contexts"][0]["context"]["namespace"]
    if not allowed(env, ns):
        raise ValueError("namespace")
    with tempfile.TemporaryDirectory() as d:
        path = os.path.join(d, "config")
        with open(path, "x") as f:
            json.dump(c, f)

        def kube(*args):
            p = subprocess.run(["kubectl", "--kubeconfig", path, "--cache-dir", d, "--request-timeout=16s", *args],
                               capture_output=True, timeout=19)
            if p.returncode:
                raise PermissionError() if b"forbidden" in p.stderr.lower() else RuntimeError()
            return p.stdout

        coverage = ns
        pods = json.loads(kube("get", "--raw", "/api/v1/namespaces/" + ns + "/pods"))["items"]
        stats = dict(pods=len(pods), coverage=coverage, logStreams=0, failedStreams=0, lines=0, errors=0)
        try:
            metrics = json.loads(kube("get", "--raw", "/apis/metrics.k8s.io/v1beta1/" +
                                      ("" if coverage == "*" else "namespaces/" + ns + "/") + "pods"))["items"]
            stats["metrics"] = len(metrics)
            stats["cpuMemorySamples"] = sum(1 for m in metrics for v in m.get("containers", [])
                                             if all(k in v["usage"] for k in ("cpu", "memory")))
        except (PermissionError, RuntimeError, subprocess.TimeoutExpired) as e:
            stats["metrics"] = "forbidden" if isinstance(e, PermissionError) else "unavailable"
        findings, streams = [], []
        for p in pods:
            m, s = p["metadata"], p["status"]
            if not allowed(env, m["namespace"]) or s["phase"] == "Succeeded" or m.get("deletionTimestamp"):
                continue
            owner = (m.get("ownerReferences") or [m])[0]
            service = re.sub(r"-[a-z0-9]{8,10}$", "", owner["name"]) if owner.get("kind") == "ReplicaSet" else owner["name"]
            for v in s.get("containerStatuses", []) + s.get("initContainerStatuses", []):
                state = v["state"]
                reason = (state.get("waiting") or state.get("terminated") or {}).get("reason")
                if reason in FAILURES:
                    findings += finding(env, m["namespace"], service, reason, 1)
                if not c.get("skipRunning") and "running" in state:
                    streams.append((m["namespace"], m["name"], v["name"], service))

        def stream(t):
            namespace, pod, container, service = t
            try:
                query = urllib.parse.urlencode(dict(container=container, sinceSeconds=300, limitBytes=524288))
                text = kube("get", "--raw", "/api/v1/namespaces/" + namespace + "/pods/" + pod + "/log?" + query).decode(errors="replace")
                cases = text.splitlines()
                groups = collections.Counter()
                for line in cases:
                    rule = classify(line)
                    if rule != "unclassified":
                        groups[rule, fault_site(line, rule)] += 1
                n = sum(groups.values())
                found = []
                for (rule, location), count in groups.items():
                    if rule in ("panic", "schema") or count >= 5 and count * 100 >= len(cases):
                        found += finding(env, namespace, service, rule, count, location)
                return len(cases), n, found, len(text.encode()) >= 524288
            except Exception:
                return None
        with concurrent.futures.ThreadPoolExecutor(6) as pool:
            for sample in pool.map(stream, streams):
                if sample is None:
                    stats["failedStreams"] += 1
                    continue
                stats["logStreams"] += 1
                stats["lines"] += sample[0]
                stats["errors"] += sample[1]
                findings += sample[2]
                if sample[3]:
                    stats["truncated"] = stats.get("truncated", 0) + 1
        return stats, findings



def probe(t):
    name, c = t
    kind, env = name.split("-", 1)
    scope = c.get("collectorNamespaces")
    if scope is not None and (not isinstance(scope,list) or not scope or not all(isinstance(n,str) and token(n) for n in scope)):
        return name, {"status": "unsupported-binding"}, []
    handle = _scope.set(tuple(scope) if scope else None)
    try:
        if scope and kind == "elk" and not check_product(c):
            return name, {"status":"provider-mismatch"}, []
        stats, findings = {"kubernetes": kubernetes, "elk": elk, "grafana": grafana, "clickhouse": clickhouse}[kind](env, c)
        stats.setdefault("status", "ok")
        return name, stats, findings
    except urllib.error.HTTPError as e:
        return name, {"status": "http-" + str(e.code)}, []
    except TimeoutError:
        return name, {"status": "read-timeout"}, []
    except urllib.error.URLError as e:
        return name, {"status": "read-timeout" if isinstance(e.reason, TimeoutError) else "connection-error"}, []
    except Exception as e:
        return name, {"status": re.sub(r"[^a-z0-9-]", "-", type(e).__name__.lower())[:100]}, []
    finally:
        _scope.reset(handle)


def collect(configs):
    summary, items = {}, []
    with concurrent.futures.ThreadPoolExecutor(4) as pool:
        for k, stats, findings in pool.map(probe, configs.items()):
            summary[k] = stats
            items += findings
    return {"summary": summary, "items": items}


if __name__ == "__main__":
    print(json.dumps(collect(json.load(sys.stdin)), separators=(",", ":")))
