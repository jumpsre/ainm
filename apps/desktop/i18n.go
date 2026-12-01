package main

import "strings"

// Languages the interface is written in. The first is the source language.
const (
	langEN = "en"
	langZH = "zh-Hans"
)

var messages = map[string]map[string]string{
	langEN: {
		"app.title":           "AI Network Manager",
		"demo.badge":          "DEMO",
		"demo.notice":         "Feasibility build: the connection state below is a local demonstration. No network connection is made.",
		"state.disconnected":  "Not connected",
		"state.connecting":    "Connecting…",
		"state.connected":     "Connected (demo)",
		"state.disconnecting": "Disconnecting…",
		"action.connect":      "Connect",
		"action.cancel":       "Cancel",
		"action.disconnect":   "Disconnect",
		"action.wait":         "Please wait",
		"duration":            "Duration",
		"rate.title":          "Network interface throughput (real counters of this machine)",
		"rate.up":             "Upload",
		"rate.down":           "Download",
		"rate.waiting":        "Waiting for the second sample…",
		"rate.unsupported":    "Not supported on this platform yet",
		"rate.error":          "Could not read the interface counters",
		"rate.chart":          "Throughput over the last 60 seconds",
		"settings.theme":      "Theme",
		"settings.language":   "Language",
		"theme.system":        "System",
		"theme.light":         "Light",
		"theme.dark":          "Dark",
		"lang.auto":           "Auto",
		"tray.tooltip":        "AI Network Manager (demo build)",
		"tray.demo":           "%s (demo)",
		"tray.show":           "Show window",
		"tray.quit":           "Quit",
	},
	langZH: {
		"app.title":           "AI Network Manager",
		"demo.badge":          "演示",
		"demo.notice":         "可行性验证版本：下方的连接状态为本地演示，不会建立任何网络连接。",
		"state.disconnected":  "未连接",
		"state.connecting":    "正在连接…",
		"state.connected":     "已连接（演示）",
		"state.disconnecting": "正在断开…",
		"action.connect":      "连接",
		"action.cancel":       "取消",
		"action.disconnect":   "断开",
		"action.wait":         "请稍候",
		"duration":            "持续时间",
		"rate.title":          "本机网卡实时速率（真实计数）",
		"rate.up":             "上行",
		"rate.down":           "下行",
		"rate.waiting":        "等待第二次采样…",
		"rate.unsupported":    "当前平台暂不支持",
		"rate.error":          "无法读取网卡计数",
		"rate.chart":          "最近 60 秒的速率",
		"settings.theme":      "主题",
		"settings.language":   "语言",
		"theme.system":        "跟随系统",
		"theme.light":         "浅色",
		"theme.dark":          "深色",
		"lang.auto":           "自动",
		"tray.tooltip":        "AI Network Manager（演示版本）",
		"tray.demo":           "%s（演示）",
		"tray.show":           "显示窗口",
		"tray.quit":           "退出",
	},
}

// resolveLang maps a locale tag to a language the interface is written in.
func resolveLang(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "zh") {
		return langZH
	}
	return langEN
}

// tr returns the message for key in lang, falling back to English and then
// to the key itself, so a missing translation is visible rather than blank.
func tr(lang, key string) string {
	if s, ok := messages[lang][key]; ok {
		return s
	}
	if s, ok := messages[langEN][key]; ok {
		return s
	}
	return key
}
