#!/usr/bin/env bash
# lint/rule-id-unique.sh — 规则 ID 唯一性 checker（rule/rule_type.md R-TYPE 契约：规则 ID 全局稳定、拆分不改号）
#   扫描 rule/*.md 的规则条目标题（`^## R-<组>-<数字>` 形态），任何重复 ID 即失败。
# 用法：lint/rule-id-unique.sh [repo-root]
# 退出码：0=无重复  1=有重复 ID
set -euo pipefail
cd "${1:-$(dirname "$0")/..}"

fail=0
seen=""

while IFS= read -r f; do
  # 条目标题：## R-<组>-<n>（组=大写字母/连字符；允许标题尾注）
  while IFS= read -r line; do
    id="$(sed -E 's/^## (R-[A-Za-z]+-[0-9]+).*/\1/' <<<"$line")"
    [ "$id" = "$line" ] && continue   # 不是规则条目行，跳过
    if grep -qxF "$id" <<<"$seen"; then
      echo "DUP  $id  in $f"
      fail=1
    else
      seen+="$id"$'\n'
    fi
  done < <(grep -E '^## R-[A-Za-z]+-[0-9]+' "$f")
done < <(ls rule/*.md | sort)

if [ "$fail" -ne 0 ]; then
  echo "✗ rule-id-unique lint FAIL"
  exit 1
fi
echo "✓ rule-id-unique lint 通过（rule/*.md 条目 ID 无重复）"
