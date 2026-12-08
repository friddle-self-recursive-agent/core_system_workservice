// deploy_fingerprint317.go —— 部署面宿主会话执行件指纹对账（issue #317，2026-12-08）。
//
// 背景：部署机 ~/bin/service-session.mjs 与仓内 connectors/dsh 版本代际漂移（#312 热补
// 落部署版、#331/#337 落仓内版，各自演化只能人肉 diff 发现）。#317 口径：仓内=单一权威源，
// 部署面从仓 install.sh 安装；本文件=部署面启动时对账装置——cored 启动即按同一清单逐文件
// sha256 对账（~/bin vs 仓内），漂移即告警日志（缺口可见；不阻断启动零翻转）。
//
// 红线自检：清单=connectors/dsh/install.sh 同一份 ARTIFACTS 词形（声明面单一事实——两处
// 逐文件同口径）；代码只做通用解释器（对 deploy 面/仓面两路径逐文件 hash 对比，无业务分支）。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// deployFingerprintArtifacts317 #317 指纹对账清单——与 connectors/dsh/install.sh 的
// ARTIFACTS 同一份词形（部署安装与启动巡检逐文件同口径；增删文件两处同步改）。
var deployFingerprintArtifacts317 = []string{
	"service-session.mjs",
	"service-session.sh",
	"task-spawn.sh",
	"ignite-loop.sh",
}

// fileSHA256Hex256 逐文件 sha256（缺席/不可读=("", err)——对账侧显式注记不编造）。
func fileSHA256Hex256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// repoHostArtifactsDir317 仓内宿主会话执行件目录解析：显式 env 覆盖词优先（ops 杠杆——
// 指向任一仓 checkout 的 connectors/dsh；缺省零配置=可执行文件同名目录的 connectors/dsh，
// 本仓=宿主件权威源）；两路都解析失败=零对账（诚实缺席，不猜路径）。
func repoHostArtifactsDir317() string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_HOST_ARTIFACTS_REPO_DIR")); v != "" {
		// 显式 env 指向非目录/不存在路径 → 不可解析=零对账（诚实缺席，不猜路径；
		// 包装层落跳过词形，比矩阵四连缺席噪声更可见）。
		if st, err := os.Stat(v); err == nil && st.IsDir() {
			return v
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(real), "..", "connectors", "dsh")
}

// checkDeployFingerprint317 启动对账入口：解析部署面（~/bin）与仓内（connectors/dsh）目录后
// 走 fingerprint317Report 对账矩阵。仓面缺席=显式告警不中断启动（对账是巡检动作，零翻转
// ——不阻断既有装配链）。
func checkDeployFingerprint317(logf func(string, ...any)) bool {
	repoDir := repoHostArtifactsDir317()
	if repoDir == "" {
		logf("[deploy-fingerprint] #317 仓内宿主件目录缺席（可执行文件路径不可解析）——指纹对账跳过（部署面漂移不可见，缺口留痕）")
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		logf("[deploy-fingerprint] #317 HOME 不可解析——指纹对账跳过（%v）", err)
		return false
	}
	return fingerprint317Report(logf, filepath.Join(home, "bin"), repoDir)
}

// fingerprint317Report 对账矩阵：部署面 vs 仓内逐文件 sha256 比对，drifted=true 有任一
// 漂移/缺席；日志词形「[deploy-fingerprint]」（巡检锚）。目录参数化——测试可注入隔离夹具。
func fingerprint317Report(logf func(string, ...any), deployDir, repoDir string) bool {
	drifted := false
	for _, name := range deployFingerprintArtifacts317 {
		dep := filepath.Join(deployDir, name)
		repo := filepath.Join(repoDir, name)
		dh, derr := fileSHA256Hex256(dep)
		rh, rerr := fileSHA256Hex256(repo)
		switch {
		case derr != nil && rerr != nil:
			logf("[deploy-fingerprint] #317 %s 两侧均缺席（部署面+仓面）——漂移不可判，留痕", name)
			drifted = true
		case derr != nil:
			logf("[deploy-fingerprint] #317 %s 部署面缺席（repo sha256=%s…）——部署面落后，走 connectors/dsh/install.sh 安装", name, short317(rh))
			drifted = true
		case rerr != nil:
			logf("[deploy-fingerprint] #317 %s 仓内缺席（deploy sha256=%s…）——清单与仓实体漂移（install.sh ARTIFACTS 与文件不同步），先补仓", name, short317(dh))
			drifted = true
		case dh != rh:
			logf("[deploy-fingerprint] #317 %s 代际漂移：deploy=%s… repo=%s…——部署面非仓内产物，走 connectors/dsh/install.sh 对齐（禁部署侧手工热改）", name, short317(dh), short317(rh))
			drifted = true
		default:
			logf("[deploy-fingerprint] #317 %s 一致（sha256=%s…）", name, short317(dh))
		}
	}
	if drifted {
		logf("[deploy-fingerprint] #317 部署面与仓内存在漂移——单一权威源=仓内 connectors/dsh，执行 connectors/dsh/install.sh 对齐后重启（生产实际执行 ~/bin 版，漂移=生产行为与仓内迭代脱节）")
	}
	return drifted
}

// short317 hash 前十六位（对账日志词形——与 install.sh 打印前缀同宽）。
func short317(hexHash string) string {
	if len(hexHash) > 16 {
		return hexHash[:16]
	}
	return hexHash[:16]
}
