#!/usr/bin/env bash
# R-DOC-6 元数据侧车检查（rule/rule_doc.md）：
#   每篇 tracked *.md 同目录必须有 <name>.md.metadatainfo；
#   侧车必须含 tags: 且至少一项 {tag: ..., tag_type: ...}；importance: 0-100。
# 用法：lint/metadatainfo.sh [repo-root]（缺省=本仓根；可传 ../core_system_instance）
# 运行时验收报告（acceptance/ 根，gitignored）不在 tracked 集合内，自动跳过。
set -euo pipefail
cd "${1:-$(dirname "$0")/..}"

fail=0
count=0

while IFS= read -r f; do
  count=$((count + 1))
  meta="$f.metadatainfo"
  if [ ! -f "$meta" ]; then
    echo "MISSING  $meta"
    fail=1
    continue
  fi
  if ! grep -q '^tags:' "$meta"; then
    echo "NO_TAGS  $meta"
    fail=1
  fi
  if ! grep -Eq '^[[:space:]]*-[[:space:]]*\{[[:space:]]*tag:[[:space:]]*[^,}]+,[[:space:]]*tag_type:[[:space:]]*[a-z_-]+([[:space:]]*,[[:space:]]*relevance:[[:space:]]*(100|[1-9]?[0-9]))?[[:space:]]*\}' "$meta"; then
    echo "BAD_TAG  $meta"
    fail=1
  fi
  imp="$(awk -F': *' '/^importance:/{print $2; exit}' "$meta")"
  if ! [[ "${imp:-}" =~ ^[0-9]+$ ]] || [ "$imp" -lt 0 ] || [ "$imp" -gt 100 ]; then
    echo "BAD_IMPORTANCE  $meta (${imp:-missing})"
    fail=1
  fi
  hs="$(awk -F': *' '/^human_score:/{print $2; exit}' "$meta")"
  if [ -n "${hs:-}" ] && [ "${hs}" != "null" ]; then
    if ! [[ "${hs}" =~ ^[0-9]+$ ]] || [ "$hs" -lt 0 ] || [ "$hs" -gt 100 ]; then
      echo "BAD_HUMAN_SCORE  $meta ($hs)"
      fail=1
    fi
  fi
  if grep -q '^labels:' "$meta"; then
    in_labels=0
    while IFS= read -r ln; do
      if [[ "$ln" =~ ^labels:[[:space:]]*$ ]]; then
        in_labels=1
        continue
      fi
      if [ "$in_labels" -eq 1 ]; then
        if [[ "$ln" =~ ^[[:space:]]*$ ]] || [[ "$ln" =~ ^[[:space:]]*# ]]; then
          continue
        fi
        if [[ ! "$ln" =~ ^[[:space:]]+-[[:space:]]+ ]]; then
          if [[ "$ln" =~ ^[A-Za-z0-9_-]+: ]]; then
            in_labels=0
            continue
          fi
          echo "BAD_LABEL  $meta ($ln)"
          fail=1
          continue
        fi
        item="${ln#*- }"
        lkey="${item%%:*}"
        lval="${item#*:}"
        lkey="$(printf '%s' "$lkey" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
        lval="$(printf '%s' "$lval" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//;s/^"//;s/"$//;s/^'"'"'//;s/'"'"'$//')"
        if [ -z "$lkey" ] || [ -z "$lval" ] || [[ "$item" != *:* ]]; then
          echo "BAD_LABEL  $meta ($ln)"
          fail=1
          continue
        fi
        case "$lkey" in
          core/trigger-run)
            [[ "$lval" =~ ^[0-9]{1,18}$ ]] || { echo "BAD_TRIGGER_LABEL  $meta ($lkey=$lval)"; fail=1; }
            ;;
          core/trigger-event)
            [[ "$lval" =~ ^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$ ]] || { echo "BAD_TRIGGER_LABEL  $meta ($lkey=$lval)"; fail=1; }
            ;;
          core/trigger-issue)
            [[ "$lval" =~ ^[A-Za-z0-9][A-Za-z0-9_./:#-]{0,191}$ ]] || { echo "BAD_TRIGGER_LABEL  $meta ($lkey=$lval)"; fail=1; }
            ;;
          core/trigger-kind)
            [[ "$lval" =~ ^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$ ]] || { echo "BAD_TRIGGER_LABEL  $meta ($lkey=$lval)"; fail=1; }
            ;;
          core/lesson-repeat)
            [[ "$lval" =~ ^[1-9][0-9]{0,5}$ ]] || { echo "BAD_TRIGGER_LABEL  $meta ($lkey=$lval)"; fail=1; }
            ;;
        esac
      fi
    done < "$meta"
  fi
done < <(git ls-files '*.md')

while IFS= read -r m; do
  doc="${m%.metadatainfo}"
  if [ ! -f "$doc" ]; then
    echo "ORPHAN  $m"
    fail=1
  fi
done < <(git ls-files '*.md.metadatainfo')

if [ "$fail" -ne 0 ]; then
  echo "✗ metadatainfo lint FAIL"
  exit 1
fi
echo "✓ metadatainfo lint 通过（$count 篇）"
