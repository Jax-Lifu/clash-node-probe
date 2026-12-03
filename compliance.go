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

// ISO 3166-1 alpha-2，来自 IANA tzdata 的 iso3166.tab。
const isoRegions = " AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ " +
	"BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR " +
	"CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR " +
	"GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU " +
	"ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ " +
	"LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ " +
	"MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF " +
	"PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI " +
	"SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR " +
	"TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW "

func IsISORegionCode(code string) bool {
	return len(code) == 2 && strings.Contains(isoRegions, " "+code+" ")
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

// EgressObservation 保存同一个公网 IP 的在线归属证据与本地 MMDB 结果。
type EgressObservation struct {
	IP     string   `json:"ip,omitempty"`
	Online []string `json:"online_regions,omitempty"`
	MMDB   string   `json:"mmdb_region,omitempty"`
}

func (o EgressObservation) region() string {
	for _, cc := range o.Online {
		if IsISORegionCode(cc) {
			return cc
		}
	}
	if IsISORegionCode(o.MMDB) {
		return o.MMDB
	}
	return ""
}

type egressEvidence struct {
	exits           []EgressObservation
	invalid         []string
	unpairedRegions []string
}

func (e *egressEvidence) record(rawIP, country string, mmdb *MmdbReader) {
	rawIP, _, _ = strings.Cut(strings.TrimSpace(rawIP), "\n")
	rawIP = strings.TrimSpace(rawIP)
	ip, reason := ValidatePublicIP(rawIP)
	country = NormalizeCountryCode(country)
	if ip == "" {
		// 未携带可用 IP 的地区信号可以否决受限地区，不能为另一个 IP 证明归属。
		if IsISORegionCode(country) && !containsStr(e.unpairedRegions, country) {
			e.unpairedRegions = append(e.unpairedRegions, country)
		}
		if rawIP != "" && reason != "格式无效" {
			e.invalid = append(e.invalid, reason)
		}
		return
	}
	idx := 0
	for idx < len(e.exits) && e.exits[idx].IP != ip {
		idx++
	}
	if idx == len(e.exits) {
		o := EgressObservation{IP: ip}
		if mmdb != nil {
			o.MMDB = NormalizeCountryCode(mmdb.CountryCode(ip))
		}
		e.exits = append(e.exits, o)
	}
	if IsISORegionCode(country) && !containsStr(e.exits[idx].Online, country) {
		e.exits[idx].Online = append(e.exits[idx].Online, country)
	}
}

func (e *egressEvidence) needsFallback() bool {
	if len(e.invalid) > 0 {
		return false
	}
	for _, exit := range e.exits {
		if exit.region() == "" && exit.MMDB != "PRIVATE" {
			return true
		}
	}
	return len(e.exits) == 0
}

// EvaluateEgressCompliance 将受限地区优先判为失败，再检查是否每个公网 IP 都有地区证据。
func EvaluateEgressCompliance(evidence egressEvidence, googleCode string, allowHKMOTW bool) EgressVerdict {
	exits := evidence.exits
	v := EgressVerdict{DisplayLoc: "?", DisplayIP: "?", MmdbLoc: "-", GoogleLoc: "-"}
	if len(exits) > 0 {
		v.DisplayIP = exits[0].IP
		if cc := exits[0].region(); cc != "" {
			v.DisplayLoc = cc
		}
	}
	google := NormalizeCountryCode(googleCode)
	if google != "" {
		v.GoogleLoc = google
	}
	online := append([]string(nil), evidence.unpairedRegions...)
	var local []string
	missing := 0
	for _, exit := range exits {
		online = append(online, exit.Online...)
		local = append(local, exit.MMDB)
		if exit.region() == "" {
			missing++
		}
	}
	local = uniqueStrings(local)
	if len(local) > 0 {
		v.MmdbLoc = strings.Join(local, "/")
	}
	if len(evidence.invalid) > 0 {
		v.CheckLabel = fmt.Sprintf("FAIL(%s)", evidence.invalid[0])
		return v
	}
	if containsStr(local, "PRIVATE") {
		v.CheckLabel = "FAIL(非公网IP)"
		return v
	}
	for _, restricted := range []string{"CN", "HK", "MO", "TW"} {
		if restricted != "CN" && allowHKMOTW {
			continue
		}
		direct := containsStr(online, restricted) || containsStr(local, restricted)
		if !direct && google != restricted {
			continue
		}
		switch {
		case !direct && restricted == "CN":
			v.CheckLabel = "FAIL(Google送中:CN)"
		case !direct:
			v.CheckLabel = fmt.Sprintf("FAIL(Google判定:%s)", restricted)
		case restricted == "CN" && (len(exits) > 1 || v.DisplayLoc != "CN"):
			v.CheckLabel = "FAIL(分流含中国IP)"
		case restricted == "CN":
			v.CheckLabel = "FAIL(中国IP)"
		default:
			v.CheckLabel = fmt.Sprintf("FAIL(港澳台IP:%s)", restricted)
		}
		if v.DisplayLoc == "?" {
			v.DisplayLoc = restricted
		} else if v.DisplayLoc != restricted {
			v.DisplayLoc += "/" + restricted
		}
		return v
	}
	switch {
	case len(exits) == 0:
		v.CheckLabel = "UNVERIFIED(未知IP)"
	case missing > 0:
		v.CheckLabel = fmt.Sprintf("UNVERIFIED(%d个出口归属未知)", missing)
	default:
		v.OK = true
		v.CheckLabel = "PASS"
	}
	return v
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
