package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"os"
	"strings"
	"unicode"
)

func runeDisplayWidth(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) || r == '\ufe0f' || r == '\u200d' {
		return 0
	}
	if r >= 0x1F1E6 && r <= 0x1F1FF {
		return 1
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE19) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF)
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

func padRight(s string, targetWidth int) string {
	pad := targetWidth - displayWidth(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

func formatDelays(delays []*int) string {
	if len(delays) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(delays))
	for _, d := range delays {
		if d == nil {
			parts = append(parts, "超时")
		} else {
			parts = append(parts, fmt.Sprintf("%dms", *d))
		}
	}
	return strings.Join(parts, " / ")
}

type ReportParams struct {
	ModeLabel            string
	TargetGroup          string
	Groups               []ProxyGroupInfo
	CurrentNode          string
	CurrentIsHKMOTW      bool
	TotalNodes           int
	ExcludedHKMOTWCount  int
	ReachableCount       int
	Results              []*NodeResult
	ShowIP               bool
	SkipHTTP             bool
	Services             ProbeServices
	SpeedTest            bool
	SwitchedTo           string
	SwitchAlreadyCurrent bool
	SwitchError          string
	SwitchNote           string
	ExportedPath         string
	ExportedCount        int
}

// RecommendBestNode 在出口和所选内置服务全部通过的候选中比较稳定性、均值和抖动。
func RecommendBestNode(results []*NodeResult, services ProbeServices) *NodeResult {
	var best *NodeResult
	for _, n := range results {
		if n.IPOK && services.passed(n) && (best == nil || candidateLess(n, best, false, services)) {
			best = n
		}
	}
	return best
}

func displayIPCheck(label string, showIP bool) string {
	// 公网校验可能将具体地址放在内层括号中，如 FAIL(FakeIP(198.18.0.1))。
	if !showIP && strings.HasSuffix(label, "))") {
		at := strings.LastIndex(label, "(")
		if at >= 0 && at < len(label)-2 {
			if _, err := netip.ParseAddr(label[at+1 : len(label)-2]); err == nil {
				return label[:at] + ")"
			}
		}
	}
	return label
}

func formatJitterSuffix(r *NodeResult) string {
	if jitter, ok := r.Jitter(); ok && jitter > 0 {
		return fmt.Sprintf(", 抖动 %dms", jitter)
	}
	return ""
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	st, err := f.Stat()
	return err == nil && (st.Mode()&os.ModeCharDevice) != 0
}

func useColorOutput() bool {
	return isTerminalFile(os.Stdout) && os.Getenv("NO_COLOR") == ""
}

func colorizeTableCell(raw string, padded string, enabled bool) string {
	if !enabled {
		return padded
	}
	switch {
	case raw == "PASS" || raw == "OK" || raw == "200" || strings.HasPrefix(raw, "OK("):
		return "\033[32m" + padded + "\033[0m"
	case strings.HasPrefix(raw, "FAIL(") || strings.HasPrefix(raw, "BLOCKED") || raw == "ERR":
		return "\033[31m" + padded + "\033[0m"
	case strings.HasPrefix(raw, "CAPTCHA") || strings.HasPrefix(raw, "CF(") || raw == "SKIP":
		return "\033[33m" + padded + "\033[0m"
	default:
		return padded
	}
}

func renderAlignedTable(headers []string, rows [][]string) {
	renderAlignedTableColored(headers, rows, false)
}

func renderAlignedTableColored(headers []string, rows [][]string, color bool) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = displayWidth(h)
		for _, row := range rows {
			if w := displayWidth(row[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}

	renderRow := func(cols []string, applyColor bool) string {
		padded := make([]string, len(cols))
		for i, c := range cols {
			p := padRight(c, widths[i])
			if applyColor {
				p = colorizeTableCell(c, p, true)
			}
			padded[i] = p
		}
		return strings.Join(padded, " | ")
	}

	sepParts := make([]string, len(widths))
	for i, w := range widths {
		sepParts[i] = strings.Repeat("-", w)
	}

	fmt.Println(renderRow(headers, false))
	fmt.Println(strings.Join(sepParts, "-+-"))
	for _, row := range rows {
		fmt.Println(renderRow(row, color))
	}
}

func formatGroupsSummary(groups []ProxyGroupInfo) string {
	const maxShow = 6
	limit := len(groups)
	if limit > maxShow {
		limit = maxShow
	}
	parts := make([]string, 0, limit)
	for _, g := range groups[:limit] {
		parts = append(parts, fmt.Sprintf("%s[%s:%d]", g.Name, g.Type, g.Total))
	}
	out := strings.Join(parts, " | ")
	if len(groups) > maxShow {
		out += fmt.Sprintf(" 等共 %d 个", len(groups))
	}
	return out
}

// PrintGroups 输出当前代理配置中的所有策略组概览表格。
func PrintGroups(modeLabel, defaultGroup string, groups []ProxyGroupInfo) {
	fmt.Printf("\n运行模式: %s\n", modeLabel)
	if len(groups) == 0 {
		fmt.Println("未检测到代理策略组。")
		return
	}
	fmt.Printf("检测到 %d 个代理组（* 为默认目标组）:\n\n", len(groups))

	headers := []string{"代理组", "类型", "成员(节点)", "当前选中"}
	rows := make([][]string, 0, len(groups))
	for _, g := range groups {
		name := g.Name
		if name == defaultGroup {
			name += " *"
		}
		memberCol := fmt.Sprintf("%d(%d)", g.Total, g.NodeCount)
		nowCol := g.Now
		if nowCol == "" {
			nowCol = "-"
		}
		rows = append(rows, []string{name, g.Type, memberCol, nowCol})
	}
	renderAlignedTable(headers, rows)
	fmt.Println("\n提示: 可通过 --group <名称> 限定探测该分组成员并配合 --auto-switch 自动切换。")
}

func PrintReport(p ReportParams) {
	if p.CurrentNode != "" {
		nowTip := ""
		if p.CurrentIsHKMOTW {
			nowTip = " [注意: 当前选中为港澳台节点，建议切换]"
		}
		if p.TargetGroup != "" {
			fmt.Printf("\n运行模式: %s | 当前节点 (%s): %s%s\n", p.ModeLabel, p.TargetGroup, p.CurrentNode, nowTip)
		} else {
			fmt.Printf("\n运行模式: %s | 当前手动选择节点: %s%s\n", p.ModeLabel, p.CurrentNode, nowTip)
		}
	} else {
		fmt.Printf("\n运行模式: %s\n", p.ModeLabel)
	}
	if len(p.Groups) > 0 {
		fmt.Printf("代理组: %s\n", formatGroupsSummary(p.Groups))
	}

	passedIPCount := 0
	for _, r := range p.Results {
		if r.IPOK {
			passedIPCount++
		}
	}
	ipStat := fmt.Sprintf("出口合规: %d/%d", passedIPCount, len(p.Results))
	if p.SkipHTTP {
		ipStat = "已跳过IP校验(--skip-http)"
	}
	fmt.Printf(
		"候选池节点: %d (已预排除港澳台: %d) | 初筛可达: %d | 深度探测: %d | %s\n\n",
		p.TotalNodes,
		p.ExcludedHKMOTWCount,
		p.ReachableCount,
		len(p.Results),
		ipStat,
	)

	if len(p.Results) == 0 {
		fmt.Println("没有可达的候选节点。")
	}

	headers := []string{"节点名称", "出口"}
	if p.ShowIP {
		headers = append(headers, "出口IP")
	}
	headers = append(headers, "Google地区", "IP校验", "多轮延迟", "均值")
	if p.Services.Gemini {
		headers = append(headers, "Gemini网页", "Gemini API")
	}
	if p.Services.OpenAI {
		headers = append(headers, "OpenAI")
	}
	if p.Services.Claude {
		headers = append(headers, "Claude")
	}
	if p.Services.Maven {
		headers = append(headers, "Maven")
	}
	if p.Services.CustomURL != "" {
		headers = append(headers, "自定义")
	}
	if p.SpeedTest {
		headers = append(headers, "速率")
	}

	rows := make([][]string, 0, len(p.Results))
	for _, r := range p.Results {
		avgStr := "超时"
		if avg, ok := r.AvgDelay(); ok {
			avgStr = fmt.Sprintf("%.0fms", math.Round(avg))
		} else if r.InitialDelay != nil && len(r.RoundDelays) == 0 {
			avgStr = fmt.Sprintf("%dms", *r.InitialDelay)
		}
		row := []string{r.Name, r.EgressLoc}
		if p.ShowIP {
			row = append(row, r.EgressIP)
		}
		google := r.GoogleLoc
		switch r.GoogleCheck {
		case "TIMEOUT":
			google = "缺失(超时)"
		case "UNAVAILABLE":
			google = "缺失"
		}
		row = append(row, google, displayIPCheck(r.IPCheck, p.ShowIP), formatDelays(r.RoundDelays), avgStr)
		if p.Services.Gemini {
			row = append(row, r.GeminiWeb, r.GeminiAPI)
		}
		if p.Services.OpenAI {
			row = append(row, r.OpenAIStatus)
		}
		if p.Services.Claude {
			row = append(row, r.ClaudeStatus)
		}
		if p.Services.Maven {
			row = append(row, r.MavenStatus)
		}
		if p.Services.CustomURL != "" {
			row = append(row, r.CustomStatus)
		}
		if p.SpeedTest {
			speedStr := "-"
			if r.SpeedMBps != nil {
				speedStr = fmt.Sprintf("%.1f MB/s", *r.SpeedMBps)
			}
			row = append(row, speedStr)
		}
		rows = append(rows, row)
	}

	if len(rows) > 0 {
		renderAlignedTableColored(headers, rows, useColorOutput())
	}
	fmt.Println("\n=== 推荐切换参考 ===")
	var pending, rejected []string
	for _, n := range p.Results {
		label := displayIPCheck(n.IPCheck, p.ShowIP)
		if strings.HasPrefix(label, "UNVERIFIED") {
			pending = append(pending, n.Name+"("+label+")")
		} else if strings.HasPrefix(label, "FAIL") {
			rejected = append(rejected, n.Name+"("+label+")")
		}
	}
	if len(rejected) > 0 {
		fmt.Printf("- 出口不合规: %s\n", strings.Join(rejected, ", "))
	}
	if len(pending) > 0 {
		fmt.Printf("- 出口待核验: %s\n", strings.Join(pending, ", "))
	}
	if p.SkipHTTP {
		fmt.Println("- 已跳过出口校验，本轮没有推荐节点。")
	} else if best := RecommendBestNode(p.Results, p.Services); best != nil {
		location := best.EgressLoc
		if p.ShowIP {
			location += ", IP " + best.EgressIP
		}
		fmt.Printf("- 综合推荐: %s (出口 %s, 延迟成功率 %.0f%%", best.Name, location, best.SuccessRate()*100)
		if avg, ok := best.AvgDelay(); ok {
			fmt.Printf(", 均延迟 %.0fms%s", avg, formatJitterSuffix(best))
		}
		fmt.Println(")")
	} else {
		fmt.Println("- 没有同时满足出口与本轮服务要求的候选节点。")
	}
	if p.SwitchNote != "" {
		fmt.Printf("- 自动切换: %s\n", p.SwitchNote)
	}
	if p.SwitchedTo != "" {
		if p.SwitchAlreadyCurrent {
			fmt.Printf("- 自动切换: 代理组 [%s] 当前已是最佳节点 %s，无需重复切换\n", p.TargetGroup, p.SwitchedTo)
		} else {
			fmt.Printf("- 自动切换: 已将代理组 [%s] 切换至 %s\n", p.TargetGroup, p.SwitchedTo)
		}
	}
	if p.SwitchError != "" {
		fmt.Printf("- 自动切换失败: %s\n", p.SwitchError)
	}
	if p.ExportedPath != "" {
		fmt.Printf("- 已导出合规节点 (%d 个): %s\n", p.ExportedCount, p.ExportedPath)
	}
}

func PrintJSON(p ReportParams) error {
	type jsonNode struct {
		Name               string              `json:"name"`
		Type               string              `json:"type"`
		InitialDelayMs     *int                `json:"initial_delay_ms"`
		RoundDelaysMs      []*int              `json:"round_delays_ms"`
		AvgDelayMs         *float64            `json:"avg_delay_ms"`
		JitterMs           *int                `json:"jitter_ms"`
		SuccessRate        float64             `json:"success_rate"`
		EgressLoc          string              `json:"egress_loc"`
		EgressIP           *string             `json:"egress_ip"`
		MmdbLoc            string              `json:"mmdb_loc"`
		GoogleLoc          string              `json:"google_loc"`
		GoogleCheck        string              `json:"google_check,omitempty"`
		EgressObservations []EgressObservation `json:"egress_observations,omitempty"`
		IPOK               bool                `json:"ip_ok"`
		IPCheck            string              `json:"ip_check"`
		GeminiWeb          string              `json:"gemini_web"`
		GeminiAPI          string              `json:"gemini_api"`
		OpenAIStatus       string              `json:"openai_status,omitempty"`
		ClaudeStatus       string              `json:"claude_status,omitempty"`
		MavenStatus        string              `json:"maven_status"`
		CustomStatus       string              `json:"custom_status,omitempty"`
		SpeedMBps          *float64            `json:"speed_mbps,omitempty"`
	}
	outNodes := make([]jsonNode, 0, len(p.Results))
	for _, r := range p.Results {
		var avgPtr *float64
		if avg, ok := r.AvgDelay(); ok {
			rounded := math.Round(avg*10) / 10
			avgPtr = &rounded
		}
		var jitterPtr *int
		if jitter, ok := r.Jitter(); ok {
			j := jitter
			jitterPtr = &j
		}
		var ipPtr *string
		if p.ShowIP {
			ipCopy := r.EgressIP
			ipPtr = &ipCopy
		}
		rounds := r.RoundDelays
		if rounds == nil {
			rounds = []*int{}
		}
		var openAIStr, claudeStr, customStr string
		if p.Services.OpenAI {
			openAIStr = r.OpenAIStatus
		}
		if p.Services.Claude {
			claudeStr = r.ClaudeStatus
		}
		if p.Services.CustomURL != "" {
			customStr = r.CustomStatus
		}
		observations := append([]EgressObservation(nil), r.EgressObservations...)
		if !p.ShowIP {
			for i := range observations {
				observations[i].IP = ""
			}
		}
		outNodes = append(outNodes, jsonNode{
			Name:               r.Name,
			Type:               r.ProxyType,
			InitialDelayMs:     r.InitialDelay,
			RoundDelaysMs:      rounds,
			AvgDelayMs:         avgPtr,
			JitterMs:           jitterPtr,
			SuccessRate:        math.Round(r.SuccessRate()*1000) / 1000,
			EgressLoc:          r.EgressLoc,
			EgressIP:           ipPtr,
			MmdbLoc:            r.MmdbLoc,
			GoogleLoc:          r.GoogleLoc,
			GoogleCheck:        r.GoogleCheck,
			EgressObservations: observations,
			IPOK:               r.IPOK,
			IPCheck:            displayIPCheck(r.IPCheck, p.ShowIP),
			GeminiWeb:          r.GeminiWeb,
			GeminiAPI:          r.GeminiAPI,
			OpenAIStatus:       openAIStr,
			ClaudeStatus:       claudeStr,
			MavenStatus:        r.MavenStatus,
			CustomStatus:       customStr,
			SpeedMBps:          r.SpeedMBps,
		})
	}
	recommendedNode := ""
	if !p.SkipHTTP {
		if best := RecommendBestNode(p.Results, p.Services); best != nil {
			recommendedNode = best.Name
		}
	}
	groupsOut := p.Groups
	if groupsOut == nil {
		groupsOut = []ProxyGroupInfo{}
	}
	payload := map[string]any{
		"mode":                   p.ModeLabel,
		"target_group":           p.TargetGroup,
		"groups":                 groupsOut,
		"current_node":           p.CurrentNode,
		"current_node_is_hkmotw": p.CurrentIsHKMOTW,
		"recommended_node":       recommendedNode,
		"excluded_hkmotw_count":  p.ExcludedHKMOTWCount,
		"total_nodes":            p.TotalNodes,
		"reachable_count":        p.ReachableCount,
		"results":                outNodes,
	}
	if p.SwitchedTo != "" {
		payload["switched_to"] = p.SwitchedTo
	}
	if p.SwitchAlreadyCurrent {
		payload["switch_already_current"] = true
	}
	if p.SwitchNote != "" {
		payload["switch_note"] = p.SwitchNote
	}
	if p.SwitchError != "" {
		payload["switch_error"] = p.SwitchError
	}
	if p.ExportedPath != "" {
		payload["exported_path"] = p.ExportedPath
		payload["exported_count"] = p.ExportedCount
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}
