package main

import (
	"encoding/json"
	"fmt"
	"math"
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
	ModeLabel           string
	CurrentNode         string
	CurrentIsHKMOTW     bool
	TotalNodes          int
	ExcludedHKMOTWCount int
	ReachableCount      int
	Results             []*NodeResult
	ShowIP              bool
	SkipHTTP            bool
}

func PrintReport(p ReportParams) {
	if p.CurrentNode != "" {
		nowTip := ""
		if p.CurrentIsHKMOTW {
			nowTip = " [注意: 当前选中为港澳台节点，建议切换]"
		}
		fmt.Printf("\n运行模式: %s | 当前手动选择节点: %s%s\n", p.ModeLabel, p.CurrentNode, nowTip)
	} else {
		fmt.Printf("\n运行模式: %s\n", p.ModeLabel)
	}

	passedIPCount := 0
	for _, r := range p.Results {
		if r.IPOK {
			passedIPCount++
		}
	}
	ipStat := fmt.Sprintf("非中国/非港澳台IP合规: %d/%d", passedIPCount, len(p.Results))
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
		return
	}

	headers := []string{"节点名称", "出口", "Google地区", "IP校验", "多轮延迟", "均值", "Gemini网页", "Gemini API", "Maven"}
	if p.ShowIP {
		headers = []string{"节点名称", "出口", "出口IP", "Google地区", "IP校验", "多轮延迟", "均值", "Gemini网页", "Gemini API", "Maven"}
	}

	rows := make([][]string, 0, len(p.Results))
	for _, r := range p.Results {
		avgStr := "超时"
		if avg, ok := r.AvgDelay(); ok {
			avgStr = fmt.Sprintf("%.0fms", math.Round(avg))
		} else if r.InitialDelay != nil && len(r.RoundDelays) == 0 {
			avgStr = fmt.Sprintf("%dms", *r.InitialDelay)
		}
		var row []string
		if p.ShowIP {
			row = []string{
				r.Name,
				r.EgressLoc,
				r.EgressIP,
				r.GoogleLoc,
				r.IPCheck,
				formatDelays(r.RoundDelays),
				avgStr,
				r.GeminiWeb,
				r.GeminiAPI,
				r.MavenStatus,
			}
		} else {
			row = []string{
				r.Name,
				r.EgressLoc,
				r.GoogleLoc,
				r.IPCheck,
				formatDelays(r.RoundDelays),
				avgStr,
				r.GeminiWeb,
				r.GeminiAPI,
				r.MavenStatus,
			}
		}
		rows = append(rows, row)
	}

	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = displayWidth(h)
		for _, row := range rows {
			if w := displayWidth(row[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}

	renderRow := func(cols []string) string {
		padded := make([]string, len(cols))
		for i, c := range cols {
			padded[i] = padRight(c, widths[i])
		}
		return strings.Join(padded, " | ")
	}

	sepParts := make([]string, len(widths))
	for i, w := range widths {
		sepParts[i] = strings.Repeat("-", w)
	}

	fmt.Println(renderRow(headers))
	fmt.Println(strings.Join(sepParts, "-+-"))
	for _, row := range rows {
		fmt.Println(renderRow(row))
	}

	fmt.Println("\n=== 推荐切换参考 ===")
	if p.SkipHTTP {
		fmt.Println("- 当前使用了 --skip-http，未验证真实出口 IP 是否为中国，不给出自动推荐；请去掉 --skip-http 重新检测。")
		return
	}

	var ipVerified []*NodeResult
	var rejected []string
	for _, r := range p.Results {
		if r.IPOK {
			ipVerified = append(ipVerified, r)
		} else {
			rejected = append(rejected, fmt.Sprintf("%s(%s)", r.Name, r.IPCheck))
		}
	}
	if len(rejected) > 0 {
		fmt.Printf("- 已拦截不合规出口节点 (%d 个): %s\n", len(rejected), strings.Join(rejected, ", "))
	}

	var geminiReady []*NodeResult
	var allReady []*NodeResult
	for _, r := range ipVerified {
		if r.SuccessRate() == 1.0 && strings.HasPrefix(r.GeminiWeb, "OK(") && r.GeminiAPI == "OK" {
			geminiReady = append(geminiReady, r)
			if r.MavenStatus == "200" {
				allReady = append(allReady, r)
			}
		}
	}

	bestByDelay := func(list []*NodeResult) *NodeResult {
		var best *NodeResult
		bestAvg := math.MaxFloat64
		for _, r := range list {
			avg, ok := r.AvgDelay()
			if !ok {
				avg = 99999
			}
			if best == nil || avg < bestAvg {
				best = r
				bestAvg = avg
			}
		}
		return best
	}

	if len(allReady) > 0 {
		b := bestByDelay(allReady)
		avg, _ := b.AvgDelay()
		fmt.Printf(
			"- 综合推荐 (非中国IP + 稳定 + Gemini + Maven 200): %s (出口 %s, Google=%s, IP %s, 均延迟 %.0fms)\n",
			b.Name, b.EgressLoc, b.GoogleLoc, b.EgressIP, math.Round(avg),
		)
	}
	if len(geminiReady) > 0 {
		b := bestByDelay(geminiReady)
		avg, _ := b.AvgDelay()
		fmt.Printf(
			"- 最低延迟 Gemini 可用 (非中国IP): %s (出口 %s, Google=%s, IP %s, 均延迟 %.0fms, Maven=%s)\n",
			b.Name, b.EgressLoc, b.GoogleLoc, b.EgressIP, math.Round(avg), b.MavenStatus,
		)
	} else if len(ipVerified) > 0 {
		var stable []*NodeResult
		for _, r := range ipVerified {
			if r.SuccessRate() == 1.0 {
				stable = append(stable, r)
			}
		}
		if len(stable) == 0 {
			stable = ipVerified
		}
		b := bestByDelay(stable)
		avg, _ := b.AvgDelay()
		fmt.Printf(
			"- 暂无同时满足 100%% 稳定且 Gemini 网页/API 双通的节点；最低延迟非中国IP节点: %s (出口 %s, Google=%s, IP %s, 均延迟 %.0fms)\n",
			b.Name, b.EgressLoc, b.GoogleLoc, b.EgressIP, math.Round(avg),
		)
	} else {
		fmt.Println("- 所有候选节点均未通过非中国/非港澳台出口 IP 校验（含 Google 视角送中/送港检测），请尝试增大 --top 或更换地区过滤。")
	}
}

func PrintJSON(p ReportParams) error {
	type jsonNode struct {
		Name           string   `json:"name"`
		Type           string   `json:"type"`
		InitialDelayMs *int     `json:"initial_delay_ms"`
		RoundDelaysMs  []*int   `json:"round_delays_ms"`
		AvgDelayMs     *float64 `json:"avg_delay_ms"`
		SuccessRate    float64  `json:"success_rate"`
		EgressLoc      string   `json:"egress_loc"`
		EgressIP       *string  `json:"egress_ip"`
		MmdbLoc        string   `json:"mmdb_loc"`
		GoogleLoc      string   `json:"google_loc"`
		IPOK           bool     `json:"ip_ok"`
		IPCheck        string   `json:"ip_check"`
		GeminiWeb      string   `json:"gemini_web"`
		GeminiAPI      string   `json:"gemini_api"`
		MavenStatus    string   `json:"maven_status"`
	}
	outNodes := make([]jsonNode, 0, len(p.Results))
	for _, r := range p.Results {
		var avgPtr *float64
		if avg, ok := r.AvgDelay(); ok {
			rounded := math.Round(avg*10) / 10
			avgPtr = &rounded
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
		outNodes = append(outNodes, jsonNode{
			Name:           r.Name,
			Type:           r.ProxyType,
			InitialDelayMs: r.InitialDelay,
			RoundDelaysMs:  rounds,
			AvgDelayMs:     avgPtr,
			SuccessRate:    math.Round(r.SuccessRate()*1000) / 1000,
			EgressLoc:      r.EgressLoc,
			EgressIP:       ipPtr,
			MmdbLoc:        r.MmdbLoc,
			GoogleLoc:      r.GoogleLoc,
			IPOK:           r.IPOK,
			IPCheck:        r.IPCheck,
			GeminiWeb:      r.GeminiWeb,
			GeminiAPI:      r.GeminiAPI,
			MavenStatus:    r.MavenStatus,
		})
	}
	payload := map[string]any{
		"mode":                   p.ModeLabel,
		"current_node":           p.CurrentNode,
		"current_node_is_hkmotw": p.CurrentIsHKMOTW,
		"excluded_hkmotw_count":  p.ExcludedHKMOTWCount,
		"total_nodes":            p.TotalNodes,
		"reachable_count":        p.ReachableCount,
		"results":                outNodes,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}
