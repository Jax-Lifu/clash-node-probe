package main

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

var (
	hkMoTwKeywordRe = regexp.MustCompile(`(?i)(香港|澳門|澳门|台湾|台灣|港澳|深港|广港|沪港|京港|台北|高雄|🇭🇰|🇲🇴|🇹🇼|hong\s*kong|macau|macao|taiwan|taipei)`)
	asciiWordRe     = regexp.MustCompile(`[A-Za-z]+`)

	fakeIPv4Prefix = netip.MustParsePrefix("198.18.0.0/15")
	cgnatIPv4Pref  = netip.MustParsePrefix("100.64.0.0/10")

	reservedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("255.255.255.255/32"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
	}

	// ISO-3166-1 alpha-3 -> alpha-2 常用国家/地区映射（用于解析 Google/Gemini 内嵌的 3 位地区码，如 HKG/CHN/JPN/USA）
	iso3ToISO2 = map[string]string{
		"CHN": "CN", "CHINA": "CN", "PRC": "CN",
		"HKG": "HK", "MAC": "MO", "TWN": "TW",
		"JPN": "JP", "USA": "US", "SGP": "SG", "KOR": "KR",
		"GBR": "GB", "DEU": "DE", "FRA": "FR", "CAN": "CA",
		"AUS": "AU", "IND": "IN", "NLD": "NL", "CHE": "CH",
		"SWE": "SE", "NOR": "NO", "FIN": "FI", "DNK": "DK",
		"IRL": "IE", "ITA": "IT", "ESP": "ES", "POL": "PL",
		"RUS": "RU", "BLR": "BY", "UKR": "UA", "TUR": "TR",
		"BRA": "BR", "ARG": "AR", "MEX": "MX", "CHL": "CL",
		"MYS": "MY", "THA": "TH", "VNM": "VN", "PHL": "PH",
		"IDN": "ID", "NZL": "NZ", "ZAF": "ZA", "ARE": "AE",
		"ISR": "IL", "AUT": "AT", "BEL": "BE", "CZE": "CZ",
		"PRT": "PT", "ROU": "RO", "HUN": "HU", "GRC": "GR",
	}
)

// IsHKMOTWNodeName 判断节点名称是否属于香港、澳门或台湾节点（兼顾简繁、专线简称、旗帜 Emoji 与独立地区代码，不误伤 Network/Tomorin/MacOS/CN2 等）。
func IsHKMOTWNodeName(name string) bool {
	if hkMoTwKeywordRe.MatchString(name) {
		return true
	}
	for _, token := range asciiWordRe.FindAllString(name, -1) {
		switch strings.ToLower(token) {
		case "hk", "hkg", "mo", "tw", "twn", "tpe":
			return true
		}
		// MAC 仅匹配全大写独立词，避免误伤 Mac / MacOS 等描述
		if token == "MAC" {
			return true
		}
	}
	return false
}

// NormalizeCountryCode 统一地区代码为 2 位 ISO 写法（支持将 Google 的 HKG/CHN/JPN/USA 等 3 位码归一化）。
func NormalizeCountryCode(code string) string {
	up := strings.ToUpper(strings.TrimSpace(code))
	if mapped, ok := iso3ToISO2[up]; ok {
		return mapped
	}
	return up
}

// IsISORegionCode 判断是否为有效 2 位地区代码（排除 XX / GOOGLE / CLOUDFLARE 等非国家标签）。
func IsISORegionCode(code string) bool {
	if len(code) != 2 || code == "XX" {
		return false
	}
	for i := 0; i < 2; i++ {
		ch := code[i]
		if ch < 'A' || ch > 'Z' {
			return false
		}
	}
	return true
}

// ValidatePublicIP 校验字符串是否为合法的全局公网单播 IP。
func ValidatePublicIP(raw string) (string, string) {
	text := strings.TrimSpace(raw)
	if text == "" || text == "?" {
		return "", "未知IP"
	}
	addr, err := netip.ParseAddr(text)
	if err != nil {
		return "", "格式无效"
	}
	addr = addr.Unmap()

	if addr.Is4() {
		if fakeIPv4Prefix.Contains(addr) {
			return "", fmt.Sprintf("FakeIP(%s)", addr)
		}
		if cgnatIPv4Pref.Contains(addr) {
			return "", fmt.Sprintf("内网CGNAT(%s)", addr)
		}
	}

	if addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return "", fmt.Sprintf("非公网IP(%s)", addr)
	}

	for _, p := range reservedPrefixes {
		if p.Contains(addr) {
			return "", fmt.Sprintf("非公网IP(%s)", addr)
		}
	}
	return addr.String(), ""
}

type EgressVerdict struct {
	DisplayLoc string
	DisplayIP  string
	MmdbLoc    string
	GoogleLoc  string
	OK         bool
	CheckLabel string
}

// EvaluateEgressCompliance 综合多源探测结果（AWS/Cloudflare + 本地 Country.mmdb + Google 真实地区判定）
// 判定出口 IP 是否合规（公网、非中国，且默认非港澳台）。
func EvaluateEgressCompliance(
	observedIPs []string,
	invalidReasons []string,
	onlineCodes []string,
	mmdbCodes []string,
	googleCode string,
	allowHKMOTW bool,
) EgressVerdict {
	displayIP := "?"
	if len(observedIPs) > 0 {
		displayIP = observedIPs[0]
	}

	mmdbNorm := uniqueNonEmptyNormalized(mmdbCodes)
	onlineNorm := uniqueNonEmptyNormalized(onlineCodes)
	googleNorm := NormalizeCountryCode(googleCode)
	mmdbLocStr := "-"
	if len(mmdbNorm) > 0 {
		mmdbLocStr = strings.Join(mmdbNorm, "/")
	}
	googleLocStr := "-"
	if googleNorm != "" {
		googleLocStr = googleNorm
	}

	if len(invalidReasons) > 0 {
		return EgressVerdict{
			DisplayLoc: "?",
			DisplayIP:  displayIP,
			MmdbLoc:    mmdbLocStr,
			GoogleLoc:  googleLocStr,
			OK:         false,
			CheckLabel: fmt.Sprintf("FAIL(%s)", invalidReasons[0]),
		}
	}

	if len(observedIPs) == 0 {
		return EgressVerdict{
			DisplayLoc: "?",
			DisplayIP:  "?",
			MmdbLoc:    mmdbLocStr,
			GoogleLoc:  googleLocStr,
			OK:         false,
			CheckLabel: "FAIL(未知IP)",
		}
	}

	for _, c := range mmdbNorm {
		if c == "PRIVATE" {
			return EgressVerdict{
				DisplayLoc: "?",
				DisplayIP:  displayIP,
				MmdbLoc:    mmdbLocStr,
				GoogleLoc:  googleLocStr,
				OK:         false,
				CheckLabel: "FAIL(非公网IP)",
			}
		}
	}

	allCodes := uniqueStrings(append(append([]string{}, onlineNorm...), mmdbNorm...))
	if googleNorm != "" {
		allCodes = uniqueStrings(append(allCodes, googleNorm))
	}
	var isoCodes []string
	for _, c := range allCodes {
		if IsISORegionCode(c) {
			isoCodes = append(isoCodes, c)
		}
	}

	displayLoc := "?"
	if len(isoCodes) > 0 {
		displayLoc = isoCodes[0]
	} else if len(allCodes) > 0 {
		displayLoc = allCodes[0]
	}

	// 1. 任何观测出口 IP、本地 MMDB 或 Google 地理库识别为中国 (CN) 一律拦截
	if containsStr(allCodes, "CN") {
		reason := "FAIL(中国IP)"
		if googleNorm == "CN" && !containsStr(onlineNorm, "CN") && !containsStr(mmdbNorm, "CN") {
			reason = "FAIL(Google送中:CN)"
		} else if len(uniqueStrings(observedIPs)) > 1 || (len(uniqueStrings(isoCodes)) > 1 && isoCodes[0] != "CN") {
			reason = "FAIL(分流含中国IP)"
		}
		locLabel := "CN"
		if displayLoc != "CN" && displayLoc != "?" {
			locLabel = displayLoc + "/CN"
		}
		return EgressVerdict{
			DisplayLoc: locLabel,
			DisplayIP:  displayIP,
			MmdbLoc:    mmdbLocStr,
			GoogleLoc:  googleLocStr,
			OK:         false,
			CheckLabel: reason,
		}
	}

	// 2. 默认拦截真实出口（或 Google 视角）落在香港/澳门/台湾 (HK/MO/TW) 的节点
	if !allowHKMOTW {
		for _, blocked := range []string{"HK", "MO", "TW"} {
			if containsStr(allCodes, blocked) {
				reason := fmt.Sprintf("FAIL(港澳台IP:%s)", blocked)
				if googleNorm == blocked && !containsStr(onlineNorm, blocked) && !containsStr(mmdbNorm, blocked) {
					reason = fmt.Sprintf("FAIL(Google判定:%s)", blocked)
				}
				locLabel := blocked
				if displayLoc != blocked && displayLoc != "?" {
					locLabel = displayLoc + "/" + blocked
				}
				return EgressVerdict{
					DisplayLoc: locLabel,
					DisplayIP:  displayIP,
					MmdbLoc:    mmdbLocStr,
					GoogleLoc:  googleLocStr,
					OK:         false,
					CheckLabel: reason,
				}
			}
		}
	}

	// 3. 必须至少有一个权威来源确认了具体的非中国 2 位国家/地区代码
	if len(isoCodes) == 0 {
		return EgressVerdict{
			DisplayLoc: displayLoc,
			DisplayIP:  displayIP,
			MmdbLoc:    mmdbLocStr,
			GoogleLoc:  googleLocStr,
			OK:         false,
			CheckLabel: "FAIL(归属地未知)",
		}
	}

	return EgressVerdict{
		DisplayLoc: displayLoc,
		DisplayIP:  displayIP,
		MmdbLoc:    mmdbLocStr,
		GoogleLoc:  googleLocStr,
		OK:         true,
		CheckLabel: "PASS",
	}
}

func uniqueNonEmptyNormalized(items []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		norm := NormalizeCountryCode(it)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; !ok {
			seen[norm] = struct{}{}
			out = append(out, norm)
		}
	}
	return out
}

func uniqueStrings(items []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		if it == "" {
			continue
		}
		if _, ok := seen[it]; !ok {
			seen[it] = struct{}{}
			out = append(out, it)
		}
	}
	return out
}

func containsStr(items []string, target string) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}
