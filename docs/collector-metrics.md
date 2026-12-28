# Collector metrics

Under `spec.runtime.collector` in the active Scheme, enable the numeric archive explicitly.

```yaml
metrics:
  enabled: true
  retentionDays: 14
```

Retention accepts 1 to 90 days. Each completed polling cycle commits fixed numeric samples to `collector-metrics.sqlite` next to the configured ledger. The primary key is `(at_ms, metric)`. The writer prunes expired rows on each commit. Use a persistent local volume with SQLite locking. An archive failure is logged after the event ledger is saved and does not send the events again. Disabling the option stops writes and pruning. It does not erase the existing file.

Use `GET /v1/metrics` for the live inventory. For example, query `GET /v1/metrics/query?metric=collector.example.up&agg=last` for a configured source named `example`. The live store is bounded, resets on restart, and uses UTC calendar days for its window labels. Historical reports should query the archive read-only, with explicit start and end instants. History is never replayed into alert rules.

| Suffix | Meaning |
| --- | --- |
| up, partial, checked_unix | Complete read flag, incomplete read flag, and receipt time in seconds. A stream reports only these fields. |
| candidates, published, filtered, suppressed, unsupported, diagnostic_closed | Group and dispatch counts for the cycle. Some outcomes overlap. |
| logs, sampled, matched | Rows in scope, rows sampled, or matching HTTP requests in a rolling window, depending on the reader. |
| firing, actionable, confirmedCancellations | Reader-specific counts when returned. |

Check coverage first. A failed source supplies health only. A partial read may supply disposition counts but no complete volume. A missing metric means unknown. Rolling windows can overlap, so adding their counts cannot produce a daily request total. The live last value of a volume metric may predate a failed check. For a historical interval, compute coverage and volume separately.

```sql
SELECT metric, count(*) AS samples, min(value), max(value)
FROM samples WHERE at_ms >= ? AND at_ms < ? GROUP BY metric;
```
