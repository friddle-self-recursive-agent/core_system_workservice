#!/usr/bin/env bash
# lint/doc-final-state.sh — 终态制 checker（rule/rule_doc.md R-DOC-1/R-DOC-2）
#   concepts/ 与 rule/ 的正式概念/规则文档只展示最终结果：不得出现
#   ① 用户裁决/用户令/用户原话/审阅标注区  ② 裸日期（2026-11-xx 等）
#   ③ 版本标签 v0.x  ④ 裸 issue 引用 #NN（github.com 链接内的不拦）
# 不扫描：requirements/（原话存档）、open-questions.md（待决台账）、translate/（翻译层）、acceptance/、tmp/。
# 用法：lint/doc-final-state.sh [repo-root]
# 退出码：0=干净  1=有命中
set -euo pipefail
cd "${1:-$(dirname "$0")/..}"

fail=0
count=0

check() {
  # $1=标签 $2=正则 $3=附加排除正则（可为空）
  local label="$1" re="$2" filter="${3:-}"
  local hits
  if [ -n "$filter" ]; then
    hits=$(grep -rnE --include='*.md' -e "$re" concepts rule 2>/dev/null | grep -vE "$filter" || true)
  else
    hits=$(grep -rnE --include='*.md' -e "$re" concepts rule 2>/dev/null || true)
  fi
  if [ -n "$hits" ]; then
    echo "✗ 终态制命中 [$label]:"
    echo "$hits" | cut -c1-200
    count=$((count + $(echo "$hits" | wc -l)))
    fail=1
  fi
}

# ① 用户裁决类词形 + 审阅标注区（含节标题）
check "裁决词形"   '用户裁决|用户令|用户原话|审阅标注区' ''
# ② 裸日期
check "裸日期"     '202[0-9]-[01][0-9]-[0-3][0-9]' ''
# ③ 版本标签
check "版本标签"   'v0\.[0-9]+' ''
# ④ 裸 issue 引用（github.com 链接内不拦）
check "issue引用"  '#[0-9]{2,3}\b' 'github\.com'

if [ "$fail" -ne 0 ]; then
  echo "  共 $count 处。历史归 git，正文只留终态（R-DOC-1/R-DOC-2）。"
  echo "✗ doc-final-state lint FAIL"
  exit 1
fi
echo "✓ doc-final-state lint 通过（concepts/ rule/ 终态制零命中）"
