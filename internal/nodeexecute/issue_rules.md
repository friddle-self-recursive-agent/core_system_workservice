# Scheduled issue triage

A scheduled judge can opt in with `params.issueRules.retryAfter` (a Go duration). The same workflow scope, repository and issue must match. Active attempts hold the issue. A completed attempt holds an older, unchanged revision until its cooldown expires. An update or reopen reflected in `updated_at` bypasses the cooldown. Missing revision evidence goes to review. Manual and event-triggered runs bypass these timer rules.

To hold already reviewed notices, set all three optional fields `title`, `body` (full-match Go regular expressions), and `reviewedBefore` (past RFC 3339 timestamp). A hold records its keys and reasons in the plan. It never closes the issue. The merge node can opt into `params.codeSummary: true`. The existing verified commit and blocked-chain checks still determine whether release is allowed.

To test a rule without invoking a model, register a NodeExecuteOps named `issue-rules` with implementation type `builtin` and operation `simulate`. Supply a JSON snapshot with repository, now, rules, issues and attempts. Each issue needs a string key. Attempts contain repository, key, started and active. The simulation uses a temporary SQLite file per call. Its file reference and address describe that sandbox only and expire when the call ends. No external SQL or host path is accepted.

```json
{"repository":"sample","now":"2026-01-01T04:00:00Z","rules":{"retryAfter":"6h"},"issues":[{"key":"7","updated_at":"2026-01-01T01:00:00Z"}],"attempts":[{"repository":"sample","key":"7","started":"2026-01-01T02:00:00Z","active":false}]}
```
