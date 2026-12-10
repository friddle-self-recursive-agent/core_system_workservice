#!/bin/bash
# #361 验收桩：全程 START_CORED_* env 覆盖到临时锁/桩 cored，绝不碰在跑实例
set -u
SCRIPT=$(readlink -f "${1:-/home/friddle/bin/start-cored.sh}")
TMP=$(mktemp -d)
export TMP
trap 'cleanup_stubs; rm -rf "$TMP"' EXIT
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
PAT="python3 -m http.server $PORT"
export START_CORED_LOCK="$TMP/cored.lock" START_CORED_LOG="$TMP/start-cored.log" \
       START_CORED_BIN="$TMP/fake-cored" START_CORED_GATE_ADDR="127.0.0.1:$PORT" \
       START_CORED_GATE_SECONDS=10 FAKE_PORT="$PORT" \
       START_CORED_VERSION_GATE=skip # #460：桩无真实 commit，显式跳版本闸（否则重建换掉桩）
cat > "$TMP/fake-cored" <<'STUB'
#!/bin/bash
# #434：start-cored.sh 对齐闸会调 `cored version` 读 commit——桩按只读面处理，
# 不写锁不占端口（否则对齐探测被误当启动，词形/计数全乱）。
if [ "${1:-}" = version ]; then
  printf 'cored version=stub commit=%s built=stub\n' "${FAKE_CORED_SHA:-}"
  exit 0
fi
printf '%s\n' "$$" > "$START_CORED_LOCK"
case "${FAKE_CORED_MODE:-ready}" in
  hang) exec sleep 300 ;;
  retry-once)
    n=$(cat "$TMP/counter" 2>/dev/null || echo 0); n=$((n+1)); echo "$n" > "$TMP/counter"
    [ "$n" -lt 2 ] && exec sleep 300 ;;
esac
exec python3 -m http.server "$FAKE_PORT" --bind 127.0.0.1 >/dev/null 2>&1
STUB
chmod +x "$TMP/fake-cored"
pass=0; fail=0
ok()   { echo "PASS: $1"; pass=$((pass+1)); }
bad()  { echo "FAIL: $1"; fail=$((fail+1)); }
listen() { timeout 1 bash -c "exec 3<>/dev/tcp/127.0.0.1/$PORT" 2>/dev/null; }
wait_listen() { local i; for i in $(seq 1 20); do listen && return 0; sleep 1; done; return 1; }
wait_free()   { local i; for i in $(seq 1 8); do listen || return 0; sleep 1; done; return 1; }
cleanup_stubs() {
  local p
  for p in $(pgrep -f "$PAT" 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
  for p in $(pgrep -f "sleep 300" 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
  wait_free
}
stop_run() { # $1=主脚本 pid（含 exec 后的子进程）
  local p
  for p in $(pgrep -P "$1" 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
  kill -9 "$1" 2>/dev/null; wait "$1" 2>/dev/null
  cleanup_stubs
}

cleanup_stubs
# === T1：残留死 pid 锁 → 自动清锁 + READY ≤闸期 ===
echo 999999999 > "$TMP/cored.lock"
bash "$SCRIPT" >"$TMP/o1" 2>"$TMP/e1" & p1=$!
wait_listen && ok "T1 死 pid 锁后端口已监听" || bad "T1 未监听"
grep -q "stale-lock-reaped" "$TMP/e1" && ok "T1 告警词形 stale-lock-reaped" || bad "T1 无词形"
grep -q "stale-lock-reaped" "$TMP/start-cored.log" && ok "T1 词形落日志" || bad "T1 日志缺词形"
stop_run "$p1"

# === T2：活 cored 持锁 → 报错退出，不双跑 ===
cp /bin/sleep "$TMP/cored"; "$TMP/cored" 60 & holder=$!
echo "$holder" > "$TMP/cored.lock"
timeout 5 bash "$SCRIPT" >"$TMP/o2" 2>"$TMP/e2"; rc=$?
[ "$rc" -eq 1 ] && grep -q "不双跑" "$TMP/e2" && ok "T2 活锁拒绝启动（rc=1 不双跑）" || bad "T2 活锁未拒绝（rc=$rc）"
kill "$holder" 2>/dev/null; wait "$holder" 2>/dev/null; rm -f "$TMP/cored.lock"

# === T3：SIGKILL cored 不清锁 → 再启动自动清锁 + READY ===
FAKE_CORED_MODE=ready bash "$SCRIPT" >"$TMP/o3a" 2>"$TMP/e3a" & p3=$!
wait_listen || bad "T3a 首次未就绪"
for i in $(seq 1 10); do grep -q "ready：" "$TMP/start-cored.log" 2>/dev/null && break; sleep 1; done  # 等闸通过再杀桩，避免与闸竞争
for i in $(seq 1 5); do [ -f "$TMP/cored.lock" ] && break; sleep 1; done
dead=$(tr -d '[:space:]' < "$TMP/cored.lock" 2>/dev/null)
kill -9 "$dead" 2>/dev/null; wait "$p3" 2>/dev/null; cleanup_stubs
bash "$SCRIPT" >"$TMP/o3b" 2>"$TMP/e3b" & p4=$!
wait_listen && ok "T3b SIGKILL 残留锁后端口已监听" || bad "T3b 未监听"
grep -q "stale-lock-reaped" "$TMP/e3b" && ok "T3b 自动清锁词形" || bad "T3b 无清锁词形"
stop_run "$p4"

# === T4：挂死不 READY → 告警词形 + 自动重试一次即 READY ===
rm -f "$TMP/cored.lock" "$TMP/counter"
FAKE_CORED_MODE=retry-once bash "$SCRIPT" >"$TMP/o4" 2>"$TMP/e4" & p5=$!
wait_listen && ok "T4 重试后已监听" || bad "T4 重试后仍未监听"
grep -q "start-cored-not-ready" "$TMP/start-cored.log" && ok "T4 告警词形 start-cored-not-ready" || bad "T4 无未就绪词形"
grep -q "retry：" "$TMP/start-cored.log" && ok "T4 自动重试一次留痕" || bad "T4 无重试留痕"
[ "$(tr -d '[:space:]' < "$TMP/counter" 2>/dev/null)" = "2" ] && ok "T4 仅重试一次（桩计数=2）" || bad "T4 重试次数异常"
stop_run "$p5"

echo "=== $pass passed, $fail failed ==="
[ "$fail" -eq 0 ]
