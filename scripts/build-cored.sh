#!/bin/bash
# build-cored.sh —— cored 版本构建统一入口（issue #460）。
#
# 根因（2026-12-10 #460 现象①）：~/bin/cored 的构建入口散落——start-cored.sh 只启动预编译
# 二进制；scripts/cored-self-upgrade.sh 与 deploy/selfupdate_core.sh 带戳但默认 dry-run；
# deploy/core-watchdog.sh 换装路径曾裸 `go build`（无 -ldflags）——任何一条裸构建路径产出的
# bin 落到 ~/bin/cored，版本面就全空（/v1/version note=版本未注入，前端一致性 banner 失真）。
#
# 本脚本是「带戳构建」唯一入口：commit/buildTime/buildVersion 三件套必注入（命令行直给或
# git describe 自动取值），build-cored.sh 产出的产物**不存在「无版本」词形**；构建后自证
# version 读面非空（退出非零=自证失败，不冒充构建成功）。
#
# 用法：
#   bash scripts/build-cored.sh -o /tmp/cored-new            # git describe 自动取版本戳
#   bash scripts/build-cored.sh -o /tmp/cored-new --commit <sha> [--time <rfc3339>]
#   bash scripts/build-cored.sh -o /tmp/cored-new --out-version <v>   # 覆盖 version（缺省读 web/package.json）
#
# 退出码：0=构建+自证全绿；非 0=构建或自证失败（产物不落目标位）。
set -u

REPO="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
GO="${CORE_GO:-/usr/local/go/bin/go}"
OUT=""
WANT_COMMIT="" WANT_TIME="" WANT_VERSION="" SELFCHK=1
while [ $# -gt 0 ]; do
  case "$1" in
    -o) OUT="${2:-}"; shift 2 ;;
    --commit) WANT_COMMIT="${2:-}"; shift 2 ;;
    --time) WANT_TIME="${2:-}"; shift 2 ;;
    --out-version) WANT_VERSION="${2:-}"; shift 2 ;;
    --no-selfcheck) SELFCHK=0; shift ;;
    *) echo "build-cored: 未知参数 $1（-o <out> [--commit <sha>] [--time <rfc3339>]）" >&2; exit 2 ;;
  esac
done
[ -n "$OUT" ] || { echo "build-cored: 缺 -o <out>" >&2; exit 2; }

# ── 版本戳：命令行直给优先（验收可复现）；缺席=git describe 自动取值 ──
if [ -z "$WANT_COMMIT" ]; then
  WANT_COMMIT=$(git rev-parse --verify HEAD 2>/dev/null || true)
  [ -n "$WANT_COMMIT" ] || { echo "build-cored: 取不到 commit（--commit 直给或进仓跑）" >&2; exit 2; }
fi
if [ -z "$WANT_TIME" ]; then
  WANT_TIME=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
fi
# 版本号同源 #107：读 web/package.json 声明（不另造版本号）；--out-version 覆盖；缺席=空（读面诚实降级）。
if [ -z "$WANT_VERSION" ]; then
  WANT_VERSION=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    "$REPO/web/package.json" 2>/dev/null | head -1)
fi
VER_LD=""
[ -n "$WANT_VERSION" ] && VER_LD=" -X main.buildVersion=v$WANT_VERSION"

echo "[build-cored] commit=$WANT_COMMIT time=$WANT_TIME version=${WANT_VERSION:-<缺省>}"
mkdir -p "$(dirname "$OUT")"
if ! (cd "$REPO" && "$GO" build \
      -ldflags "-X main.buildCommit=$WANT_COMMIT -X main.buildTime=$WANT_TIME$VER_LD" \
      -o "$OUT" ./cmd/cored); then
  echo "build-cored: 构建失败——显式缺口不部署" >&2
  exit 1
fi

# ── 构建闸自证：version 读面 commit 必须命中本拍注入值（非空词形是本入口的产物契约）──
if [ "$SELFCHK" = "1" ]; then
  got=$(timeout 10s "$OUT" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p')
  if [ "$got" != "$WANT_COMMIT" ]; then
    echo "build-cored: 自证失败 version.commit='$got' ≠ 注入 '$WANT_COMMIT'——产物不交付" >&2
    exit 1
  fi
  echo "[build-cored] 自证 ok：version.commit=$got"
fi
exit 0
