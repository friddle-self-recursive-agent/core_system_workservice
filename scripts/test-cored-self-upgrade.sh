#!/bin/bash
# test-cored-self-upgrade.sh —— #372 最后一公里执行件验收桩（全程临时目录/env 注入，
# 绝不碰在跑实例——scripts/test-start-cored.sh #361 同款隔离纪律）。
#
# 部署检查失败时保留原二进制，并覆盖以下六种情形。
#   T1 版本已对齐 → aligned noop（不构建不替换部署不重启，verdict=ok）
#   T2 dry-run（默认） → 版本落后但不动二进制（verdict=ok，bin 未换）
#   T3 apply 全绿 → 构建+原子替换部署+restart+READY 探针双判据命中 → verdict=ok 且 bin 已换新
#   T4 探针失败（api 不可达）→ 自动回滚 .bak + 非零退出（escalate 语义）
#   T5 冷却窗 → 同窗二轮 SKIPPED（cooldown）
#   T6 单飞 → 在途二轮 SKIPPED（inflight）
set -u
SCRIPT=$(readlink -f "${1:-$(dirname "$0")/cored-self-upgrade.sh}")
TMP=$(mktemp -d)
trap 'cleanup; rm -rf "$TMP"' EXIT
export TMP
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
pass=0; fail=0
ok()  { echo "PASS: $1"; pass=$((pass+1)); }
bad() { echo "FAIL: $1"; fail=$((fail+1)); }
SRV_PAT="python3 -m http.server $PORT"
cleanup() {
  for p in $(pgrep -f "$SRV_PAT" 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
  return 0
}

# ── 夹具：真 git 仓（origin bare + clone）+ 桩 go/假 cored/start/http api ──
git init -q -b main --bare "$TMP/origin"
git clone -q "$TMP/origin" "$TMP/repo" 2>/dev/null
git -C "$TMP/repo" config user.email t@t
git -C "$TMP/repo" config user.name t
echo x > "$TMP/repo/a.txt"
cat > "$TMP/repo/Makefile" <<'MAKE'
deploy-check:
	@test -z "$$REJECT_SCHEME"
MAKE
git -C "$TMP/repo" add . && git -C "$TMP/repo" commit -qm base
git -C "$TMP/repo" push -q origin main
SHA0=$(git -C "$TMP/repo" rev-parse HEAD)

# /v1/version api 桩：定向伺服 JSON（http.server 直路由不了 /v1/version——迷你 handler）
cat > "$TMP/api-srv.py" <<'PYEOF'
import http.server, json, sys
port=int(sys.argv[1]); commit=sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body=json.dumps({"commit":commit,"shortCommit":commit[:7],"injected":True}).encode()
        self.send_response(200)
        self.send_header("Content-Type","application/json")
        self.send_header("Content-Length",str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self,*a): pass
http.server.HTTPServer(("127.0.0.1",port),H).serve_forever()
PYEOF
SRV_PAT="api-srv.py $PORT"

# 桩 go：产出一个「内建 commit=构建时注入值」的假 cored（版本行读 buildCommit 注入）
cat > "$TMP/fake-go" <<'STUB'
#!/bin/bash
# 用法：fake-go build -ldflags "-X main.buildCommit=<sha> ..." -o <out> ./cmd/cored
out=""
prev=""
for a in "$@"; do
  [ "$prev" = "-o" ] && out="$a"
  prev="$a"
done
sha=$(printf '%s' "$*" | sed -n 's/.*-X main\.buildCommit=\([^ "]*\).*/\1/p')
mkdir -p "$(dirname "$out")"
cat > "$out" <<EOF
#!/bin/bash
echo "cored commit=${sha:-unknown} built=fake"
EOF
chmod +x "$out"
STUB
chmod +x "$TMP/fake-go"

mk_state() { # $1=name —— 每测独立 state（冷却戳/结果文件互不串）
  mkdir -p "$TMP/state-$1"
  printf '%s' "$TMP/state-$1"
}

# 基线假 cored（线上旧版=SHA0）
cat > "$TMP/bin-old" <<EOF
#!/bin/bash
echo "cored commit=$SHA0 built=fake-old"
EOF
chmod +x "$TMP/bin-old"

# ── T1 版本已对齐 → aligned noop ──
ST=$(mk_state t1)
cp "$TMP/bin-old" "$TMP/bin-t1"
S1=$(CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-t1" CORE_GO="$TMP/fake-go" \
     CORED_SELFUPGRADE_STATE="$ST" bash "$SCRIPT" --target "$SHA0" 2>&1); rc=$?
grep -q "aligned" <<<"$S1" && [ "$rc" = "0" ] && ok "T1 aligned noop（rc=0）" || bad "T1 未按 aligned 收敛（rc=$rc out=$S1）"
verdict=$(cut -f2 "$ST/cored-self-upgrade.result" 2>/dev/null)
[ "$verdict" = "noop" ] || [ "$verdict" = "ok" ] && ok "T1 结果文件 verdict=$verdict" || bad "T1 结果 verdict 异常: $verdict"

# ── T2 dry-run（默认）→ 不动二进制（目标=前进一个提交的 origin/main——版本落后才走到 dry-run 段）──
ST=$(mk_state t2)
cp "$TMP/bin-old" "$TMP/bin-t2"
OLD_MD5=$(md5sum "$TMP/bin-t2" | cut -d' ' -f1)
echo y > "$TMP/repo/b.txt"
git -C "$TMP/repo" add . && git -C "$TMP/repo" commit -qm advance
git -C "$TMP/repo" push -q origin main
S2=$(CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-t2" CORE_GO="$TMP/fake-go" \
     CORED_SELFUPGRADE_STATE="$ST" bash "$SCRIPT" 2>&1); rc=$?
grep -q "dry-run" <<<"$S2" && [ "$rc" = "0" ] && ok "T2 dry-run 显式声明（rc=0）" || bad "T2 dry-run 未声明（rc=$rc out=$S2）"
[ "$(md5sum "$TMP/bin-t2" | cut -d' ' -f1)" = "$OLD_MD5" ] && ok "T2 dry-run 不动二进制" || bad "T2 dry-run 换了二进制"
grep -q "版本落后" "$ST/cored-self-upgrade.log" 2>/dev/null && ok "T2 留痕含版本落后行" || bad "T2 缺版本落后留痕"

# 失败必须发生在构建、替换、重启之前。
ST=$(mk_state rejected)
cp "$TMP/bin-old" "$TMP/bin-rejected"
S=$(CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-rejected" CORE_GO="$TMP/fake-go" \
    CORED_START="$TMP/no-start" CORED_SELFUPGRADE_STATE="$ST" CORED_SELFUPGRADE_READY=1 \
    REJECT_SCHEME=1 SELFUPGRADE_APPLY=1 bash "$SCRIPT" 2>&1); rc=$?
if [ "$rc" != 0 ] && grep -q "Scheme 校验失败" <<<"$S" && cmp -s "$TMP/bin-old" "$TMP/bin-rejected" && ! compgen -G "$TMP/bin-rejected.bak-selfup-*" >/dev/null; then
  ok "Scheme 校验失败时未替换二进制"
else
  bad "Scheme 检查未阻止部署（rc=$rc out=$S）"
fi

# ── T3 apply 全绿 → 替换部署+探针双判据 → ok 且 bin 已换新 ──
ST=$(mk_state t3)
cp "$TMP/bin-old" "$TMP/bin-t3"
# 目标 commit：origin/main 前进一个提交（模拟合并后的新修复）
echo z > "$TMP/repo/c.txt"
git -C "$TMP/repo" add . && git -C "$TMP/repo" commit -qm fix
git -C "$TMP/repo" push -q origin main
SHA1=$(git -C "$TMP/repo" rev-parse origin/main)
python3 "$TMP/api-srv.py" "$PORT" "$SHA1" >/dev/null 2>&1 &
# start 桩：健康闸路径直接成功（真实 READY 判据由探针段独立复核）
cat > "$TMP/start-ok" <<'STUB'
#!/bin/bash
exit 0
STUB
chmod +x "$TMP/start-ok"
S3=$(CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-t3" CORE_GO="$TMP/fake-go" \
     CORED_START="$TMP/start-ok" CORED_SELFUPGRADE_STATE="$ST" CORE_SYSTEM_ADDR="127.0.0.1:$PORT" \
     CORED_SELFUPGRADE_COOLDOWN=0 \
     SELFUPGRADE_APPLY=1 bash "$SCRIPT" 2>&1); rc=$?
grep -q "READY+版本实证" "$ST/cored-self-upgrade.log" 2>/dev/null && ok "T3 READY+版本实证双判据留痕" || bad "T3 缺双判据留痕（out=$S3）"
grep -q "verdict=ok" <<<"$S3" && [ "$rc" = "0" ] && ok "T3 verdict=ok（rc=0）" || bad "T3 未收敛 ok（rc=$rc out=$S3）"
NEWSHA=$("$TMP/bin-t3" 2>/dev/null | sed -n 's/.*commit=\([^ ]*\).*/\1/p')
[ "$(printf '%s' "$NEWSHA")" = "$SHA1" ] && ok "T3 线上 bin 已换到目标 commit" || bad "T3 bin 未替换部署（commit=$NEWSHA）"
ls "$TMP"/bin-t3.bak-selfup-* >/dev/null 2>&1 && ok "T3 .bak 留档在案" || bad "T3 无 .bak 留档"

# ── T4 探针失败（api 不可达）→ 自动回滚 + 非零退出 ──
cleanup
ST=$(mk_state t4)
cp "$TMP/bin-old" "$TMP/bin-t4"
OLD_MD5=$(md5sum "$TMP/bin-t4" | cut -d' ' -f1)
S4=$(CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-t4" CORE_GO="$TMP/fake-go" \
     CORED_START="$TMP/start-ok" CORED_SELFUPGRADE_STATE="$ST" CORE_SYSTEM_ADDR="127.0.0.1:1" \
     CORED_SELFUPGRADE_READY=2 CORED_SELFUPGRADE_COOLDOWN=0 \
     SELFUPGRADE_APPLY=1 bash "$SCRIPT" 2>&1); rc=$?
[ "$rc" != "0" ] && ok "T4 失败显式非零退出（escalate 语义）" || bad "T4 失败仍退出 0"
grep -q "PROBE FAIL" "$ST/cored-self-upgrade.log" 2>/dev/null && ok "T4 探针失败形态留痕" || bad "T4 缺失败形态"
grep -q "回滚完成" "$ST/cored-self-upgrade.log" 2>/dev/null && ok "T4 自动回滚 .bak 留痕" || bad "T4 未回滚"
[ "$(md5sum "$TMP/bin-t4" | cut -d' ' -f1)" = "$OLD_MD5" ] && ok "T4 现版已还原" || bad "T4 现版未还原"
T4V=$(cut -f2 "$ST/cored-self-upgrade.result" 2>/dev/null)
[ "$T4V" = "failed" ] && ok "T4 结果 verdict=failed" || bad "T4 结果 verdict 异常: $T4V"

# ── T5 冷却窗：同窗二轮 SKIPPED ──
ST=$(mk_state t5)
printf '%s\n' "$(date +%s)" > "$ST/cored-self-upgrade.last"
CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-old" CORE_GO="$TMP/fake-go" \
  CORED_SELFUPGRADE_STATE="$ST" CORED_SELFUPGRADE_COOLDOWN=1800 bash "$SCRIPT" >"$TMP/o5" 2>&1
grep -q "冷却窗内" "$TMP/o5" && ok "T5 冷却窗二轮 SKIPPED" || bad "T5 冷却窗未拦截"
CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-old" CORE_GO="$TMP/fake-go" \
  CORED_SELFUPGRADE_STATE="$ST" CORED_SELFUPGRADE_COOLDOWN=0 bash "$SCRIPT" >"$TMP/o5b" 2>&1
grep -q "aligned\|dry-run" "$TMP/o5b" && ok "T5 冷却窗 0=关断放行" || bad "T5 冷却窗关断不生效"

# ── T6 单飞：在途二轮 SKIPPED ──
ST=$(mk_state t6)
mkdir -p "$ST"
CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/bin-old" CORE_GO="$TMP/fake-go" \
  CORED_SELFUPGRADE_STATE="$ST" CORED_SELFUPGRADE_COOLDOWN=0 bash "$SCRIPT" >"$TMP/h1.log" 2>&1 &
h1=$!
# 立刻二轮：flock 被首轮持有 → inflight 跳过（首轮 aligned 很快结束，用慢桩拖住它）
cat > "$TMP/slow-bin" <<'STUB'
#!/bin/bash
sleep 3
echo "cored commit=unknown built=slow"
STUB
chmod +x "$TMP/slow-bin"
CORE_ROOT="$TMP" CORED_REPO="$TMP/repo" CORED_BIN="$TMP/slow-bin" CORE_GO="$TMP/fake-go" \
  CORED_SELFUPGRADE_STATE="$ST" CORED_SELFUPGRADE_COOLDOWN=0 bash "$SCRIPT" >"$TMP/h2.log" 2>&1
grep -q "已有升级在途" "$TMP/h2.log" && ok "T6 在途二轮 SKIPPED（单飞）" || bad "T6 单飞未拦截"
wait "$h1" 2>/dev/null

echo "=== $pass passed, $fail failed ==="
[ "$fail" -eq 0 ]
