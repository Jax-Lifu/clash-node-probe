package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return nil
	}
	// URL 中可能包含逗号（如 query 参数 list=a,b），不能按逗号拆分
	if strings.Contains(trimmed, "://") {
		*s = append(*s, trimmed)
		return nil
	}
	for _, part := range strings.Split(trimmed, ",") {
		if p := strings.TrimSpace(part); p != "" {
			*s = append(*s, p)
		}
	}
	return nil
}

const (
	defaultDelayURL       = "https://www.gstatic.com/generate_204"
	defaultExcludePattern = `官网|剩余|到期|套餐|流量|重置|网址`
)

func resolveMmdbPath(explicitPath string, configPath string) string {
	if explicitPath != "" {
		return explicitPath
	}
	if exeDir := executableDir(); exeDir != "" {
		nearExe := filepath.Join(exeDir, "Country.mmdb")
		if _, err := os.Stat(nearExe); err == nil {
			return nearExe
		}
	}
	if configPath != "" {
		sibling := filepath.Join(filepath.Dir(configPath), "Country.mmdb")
		if _, err := os.Stat(sibling); err == nil {
			return sibling
		}
	}
	def := filepath.Join(defaultClashDir(), "Country.mmdb")
	if _, err := os.Stat(def); err == nil {
		return def
	}
	return ""
}

func main() {
	os.Exit(run())
}

func run() int {
	// 优先处理子命令：update / upgrade / version
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "validate":
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runValidate(ctx, os.Args[2:])
		case "update", "upgrade":
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runUpdateCommand(ctx, os.Args[2:])
		case "version", "-v", "--version":
			if GitHubRepo != "" {
				fmt.Printf("clash-node-probe %s (%s/%s, repo: %s)\n", AppVersion, runtime.GOOS, runtime.GOARCH, GitHubRepo)
			} else {
				fmt.Printf("clash-node-probe %s (%s/%s)\n", AppVersion, runtime.GOOS, runtime.GOARCH)
			}
			return 0
		}
	}

	defaultConfig := filepath.Join(defaultClashDir(), "clash-verge.yaml")

	var (
		socketPath     = flag.String("socket", defaultSocketPath(), "verge-mihomo Unix Socket 路径（仅 macOS/Linux）")
		controller     = flag.String("controller", "", "HTTP External Controller 地址，如 http://127.0.0.1:9097")
		secret         = flag.String("secret", "", "HTTP External Controller 鉴权密钥（Bearer Token）")
		groupName      = flag.String("group", "", "指定代理组名称（限定探测该分组成员并用于 --auto-switch 自动切换；默认自动识别）")
		listGroups     = flag.Bool("list-groups", false, "列出当前代理配置中的所有策略组（名称、类型、成员数与当前节点）并退出")
		autoSwitch     = flag.Bool("auto-switch", false, "探测完成后自动将目标代理组切换至综合推荐节点（仅连接控制接口且未启用 --skip-http 时生效）")
		subSources     stringSliceFlag
		subProxy       = flag.String("proxy", "", "拉取 --sub 远程订阅及自动下载 mihomo 时使用的代理地址，如 http://127.0.0.1:7897")
		standalone     = flag.Bool("standalone", false, "强制使用临时隔离 mihomo 内核完成全部测速（Windows 默认自动启用）")
		configPath     = flag.String("config", defaultConfig, "Clash YAML 或 Base64/URI 订阅文件路径")
		mmdbPath       = flag.String("mmdb", "", "MaxMind Country.mmdb 路径（默认自动读取配置同目录）")
		mihomoBin      = flag.String("mihomo-bin", defaultMihomoBinPath(), "verge-mihomo / mihomo 可执行文件路径")
		noAutoDownload = flag.Bool("no-auto-download", false, "未找到 mihomo 内核时禁止自动下载")
		dnsFlag        = flag.String("dns", "", "临时 mihomo 内核使用的 DNS 服务器（逗号分隔，默认 223.5.5.5,119.29.29.29）")
		filterExpr     = flag.String("filter", "", "仅测试匹配正则的节点名称，如 '日本|新加坡'")
		excludeExpr    = flag.String("exclude", defaultExcludePattern, "排除匹配正则的节点名称")
		allowHKMOTW    = flag.Bool("allow-hk-mo-tw", false, "允许测试香港/澳门/台湾节点（默认自动排除港澳台名称及出口 IP）")
		allowHKMO      = flag.Bool("allow-hk-mo", false, "兼容别名，等同于 --allow-hk-mo-tw")
		topN           = flag.Int("top", 15, "初筛后进入多轮测速和深度检测的节点数量")
		rounds         = flag.Int("rounds", 3, "候选节点稳定性测试轮数")
		timeoutMs      = flag.Int("timeout", 4000, "mihomo 延迟测速超时毫秒数")
		httpTimeout    = flag.Int("http-timeout", 10, "真实 HTTP 与出口 IP 探测超时秒数")
		curlTimeout    = flag.Int("curl-timeout", 0, "兼容参数，等同于 --http-timeout")
		workers        = flag.Int("workers", 20, "最大并发探测数")
		delayURL       = flag.String("delay-url", defaultDelayURL, "初筛测速目标 URL")
		skipHTTP       = flag.Bool("skip-http", false, "跳过真实 HTTP 与出口 IP 探测，仅执行延迟测速")
		servicesFlag   = flag.String("services", "gemini,maven", "启用的服务探测项（逗号分隔：gemini,openai,claude,maven 或 all/none）")
		checkURL       = flag.String("check-url", "", "可选自定义 HTTP 探测 URL（检测各合规节点访问状态码）")
		speedTest      = flag.Bool("speed-test", false, "对通过合规校验的前 3 个节点执行 5MB 下载带宽测速")
		exportPath     = flag.String("export", "", "将通过出口合规校验的节点导出为精简 Clash YAML 文件")
		switchWins     = flag.Int("switch-wins", 2, "守护模式切换健康节点前，同一候选须连续胜出的轮数")
		watchInterval  = flag.Duration("watch", 0, "守护巡检间隔（如 30m），按间隔循环探测并可配合 --auto-switch 自动切换")
		showIP         = flag.Bool("show-ip", true, "在输出表格中显示真实出口 IP（默认开启）")
		hideIP         = flag.Bool("hide-ip", false, "在表格、推荐摘要和 JSON 中隐藏出口 IP")
		jsonOut        = flag.Bool("json", false, "以 JSON 格式输出结果")
	)
	flag.Var(&subSources, "sub", "订阅 URL 或本地文件（可重复传入多次，支持 Clash YAML 与 Base64/明文 vless/vmess/ss/trojan/hy2）")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintf(out, "clash-node-probe %s - Clash / Mihomo 节点连通性、真实出口 IP 与服务可用性探测工具\n\n", AppVersion)
		fmt.Fprintln(out, "用法:")
		fmt.Fprintln(out, "  clash-node-probe [flags]")
		fmt.Fprintln(out, "  clash-node-probe validate [--sub URL或文件] [--json]")
		fmt.Fprintln(out, "  clash-node-probe update [--repo owner/repo] [--proxy url] [--check] [--force]")
		fmt.Fprintln(out, "  clash-node-probe version")
		fmt.Fprintln(out, "\n常用示例:")
		fmt.Fprintln(out, "  clash-node-probe                                     # 自动连接本机 Clash Verge 或本地配置测速")
		fmt.Fprintln(out, "  clash-node-probe --list-groups                       # 查看所有代理策略组名称、类型与当前选中节点")
		fmt.Fprintln(out, "  clash-node-probe --auto-switch                       # 测速与合规探测后自动切换至综合推荐节点")
		fmt.Fprintln(out, "  clash-node-probe --services all --speed-test         # 全服务解锁探测 + Top 3 合规节点下载测速")
		fmt.Fprintln(out, "  clash-node-probe --watch 30m --auto-switch           # 每 30 分钟守护巡检并自动维持最佳合规节点")
		fmt.Fprintln(out, "  clash-node-probe --sub https://example.com/sub       # 独立拉取订阅并通过临时 mihomo 内核测速")
		fmt.Fprintln(out, "  clash-node-probe --filter '日本|新加坡' --top 10     # 仅筛选并深度探测日新节点")
		fmt.Fprintln(out, "  clash-node-probe update --check                      # 检查 GitHub Release 是否有新版本")
		fmt.Fprintln(out, "\n参数:")
		flag.PrintDefaults()
	}
	flag.Parse()

	configExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configExplicit = true
		}
	})

	allowRestrictedRegions := *allowHKMOTW || *allowHKMO
	if *curlTimeout > 0 {
		*httpTimeout = *curlTimeout
	}
	displayIP := *showIP && !*hideIP

	var filterRe, excludeRe *regexp.Regexp
	var err error
	if *filterExpr != "" {
		filterRe, err = regexp.Compile(*filterExpr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] --filter 正则无效: %v\n", err)
			return 2
		}
	}
	if *excludeExpr != "" {
		excludeRe, err = regexp.Compile(*excludeExpr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] --exclude 正则无效: %v\n", err)
			return 2
		}
	}

	services, err := parseServiceSelection(*servicesFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	services.CustomURL = strings.TrimSpace(*checkURL)
	if services.CustomURL != "" && !strings.HasPrefix(strings.ToLower(services.CustomURL), "http://") && !strings.HasPrefix(strings.ToLower(services.CustomURL), "https://") {
		fmt.Fprintln(os.Stderr, "[错误] --check-url 必须以 http:// 或 https:// 开头。")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := probeOptions{
		SocketPath:             *socketPath,
		Controller:             *controller,
		Secret:                 *secret,
		GroupName:              *groupName,
		ListGroups:             *listGroups,
		AutoSwitch:             *autoSwitch,
		SubSources:             subSources,
		SubProxy:               *subProxy,
		Standalone:             *standalone,
		ConfigPath:             *configPath,
		ConfigExplicit:         configExplicit,
		MmdbPath:               *mmdbPath,
		MihomoBin:              *mihomoBin,
		NoAutoDownload:         *noAutoDownload,
		DNSServers:             normalizeDNSServers(*dnsFlag),
		FilterRe:               filterRe,
		ExcludeRe:              excludeRe,
		AllowRestrictedRegions: allowRestrictedRegions,
		TopN:                   *topN,
		Rounds:                 *rounds,
		TimeoutMs:              *timeoutMs,
		HTTPTimeout:            *httpTimeout,
		Workers:                *workers,
		DelayURL:               *delayURL,
		SkipHTTP:               *skipHTTP,
		Services:               services,
		SpeedTest:              *speedTest,
		ExportPath:             strings.TrimSpace(*exportPath),
		DisplayIP:              displayIP,
		JSONOut:                *jsonOut,
	}

	if *switchWins < 1 {
		fmt.Fprintln(os.Stderr, "[错误] --switch-wins 必须大于零")
		return 2
	}
	if *watchInterval < 0 {
		fmt.Fprintln(os.Stderr, "[错误] --watch 不能为负数")
		return 2
	}
	if *watchInterval == 0 || opts.ListGroups {
		return runProbeOnce(ctx, opts)
	}
	opts.Watch = &watchSwitchState{required: *switchWins}
	for round := 1; ; round++ {
		if ctx.Err() != nil {
			return 0
		}
		fmt.Fprintf(os.Stderr, "\n[%s] === 第 %d 轮守护巡检（间隔 %s，Ctrl+C 退出）===\n", time.Now().Format("15:04:05"), round, *watchInterval)
		code := runProbeOnce(ctx, opts)
		if code != 0 {
			opts.Watch.reset()
		}
		if ctx.Err() != nil || code == 130 {
			return 0
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(*watchInterval):
		}
	}
}

type probeOptions struct {
	SocketPath             string
	Controller             string
	Secret                 string
	GroupName              string
	ListGroups             bool
	AutoSwitch             bool
	Watch                  *watchSwitchState
	SubSources             []string
	SubProxy               string
	Standalone             bool
	ConfigPath             string
	ConfigExplicit         bool
	MmdbPath               string
	MihomoBin              string
	NoAutoDownload         bool
	DNSServers             []string
	FilterRe               *regexp.Regexp
	ExcludeRe              *regexp.Regexp
	AllowRestrictedRegions bool
	TopN                   int
	Rounds                 int
	TimeoutMs              int
	HTTPTimeout            int
	Workers                int
	DelayURL               string
	SkipHTTP               bool
	Services               ProbeServices
	SpeedTest              bool
	ExportPath             string
	DisplayIP              bool
	JSONOut                bool
}

func runProbeOnce(ctx context.Context, opts probeOptions) int {
	var err error
	// 加载节点定义（支持多 --sub URL/本地文件合并，兼容 Clash YAML、proxy-providers 与 Base64/明文 URI 订阅）
	proxyDefs := make(map[string]map[string]any)
	useStandalone := opts.Standalone || (opts.Controller == "" && opts.SocketPath == "")
	if len(opts.SubSources) > 0 {
		for idx, src := range opts.SubSources {
			if ctx.Err() != nil {
				return 130
			}
			summary := readSubscription(ctx, src, opts.SubProxy, proxyDefs, idx+1)
			summary.print(os.Stderr, false)
		}
		if ctx.Err() != nil {
			return 130
		}
		if len(proxyDefs) == 0 {
			fmt.Fprintln(os.Stderr, "[错误] 所有订阅源均未解析出有效节点。")
			return 1
		}
		useStandalone = true
	} else {
		summary := readLocalSubscription(opts.ConfigPath, proxyDefs, 1)
		if opts.ConfigExplicit || summary.Skipped > 0 || summary.Renamed > 0 {
			summary.print(os.Stderr, false)
		}
	}

	var (
		cli         *MihomoClient
		pxData      *proxiesResponse
		cleanupCtrl func()
		modeLabel   string
	)

	if !useStandalone {
		cli, err = NewMihomoClient(opts.SocketPath, opts.Controller, opts.Secret)
		if err == nil {
			pxData, err = cli.FetchProxies(ctx)
		}
		if err != nil {
			// 自动回退到独立临时 mihomo 内核模式（兼容 Clash Verge 未启动、无 Socket 或 Windows 环境）
			if len(proxyDefs) > 0 {
				fmt.Fprintf(os.Stderr, "[提示] 控制接口不可用 (%v)，自动切换为独立隔离 mihomo 内核模式...\n", err)
				useStandalone = true
			} else {
				target := opts.SocketPath
				if opts.Controller != "" {
					target = opts.Controller
				}
				fmt.Fprintf(os.Stderr, "[错误] 无法连接控制接口 (%s): %v，且未读取到有效节点配置 (%s)\n", target, err, opts.ConfigPath)
				return 1
			}
		} else {
			if opts.Controller != "" {
				modeLabel = "外部控制接口"
			} else {
				modeLabel = "Clash Verge 控制接口"
			}
		}
	}

	mihomoBin := opts.MihomoBin
	if useStandalone {
		if len(proxyDefs) == 0 {
			fmt.Fprintf(os.Stderr, "[错误] 独立模式未找到有效代理节点配置，请检查 --config (%s) 或使用 --sub 传入订阅链接。\n", opts.ConfigPath)
			return 1
		}
		resolvedBin, binErr := EnsureMihomoBinary(ctx, mihomoBin, !opts.NoAutoDownload, opts.SubProxy)
		if binErr != nil {
			fmt.Fprintf(os.Stderr, "[错误] %v\n", binErr)
			return 1
		}
		mihomoBin = resolvedBin
		fmt.Fprintln(os.Stderr, "正在启动临时隔离 mihomo 内核进行初筛测速...")
		cli, cleanupCtrl, err = StartStandaloneController(ctx, mihomoBin, proxyDefs, opts.DNSServers)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] %v\n", err)
			return 1
		}
		defer func() {
			if cleanupCtrl != nil {
				cleanupCtrl()
			}
		}()
		pxData, err = cli.FetchProxies(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] 从独立内核获取节点列表失败: %v\n", err)
			return 1
		}
		if len(opts.SubSources) > 0 {
			modeLabel = fmt.Sprintf("独立订阅模式 (%d 个源)", len(opts.SubSources))
		} else {
			modeLabel = "独立隔离内核模式"
		}
	}

	targetGroup, targetGroupType, manualNow := resolveTargetGroup(pxData, opts.GroupName)
	groups := extractProxyGroups(pxData)
	if opts.ListGroups {
		if opts.JSONOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{
				"mode":         modeLabel,
				"target_group": targetGroup,
				"groups":       groups,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "[错误] 输出 JSON 失败: %v\n", err)
				return 1
			}
		} else {
			PrintGroups(modeLabel, targetGroup, groups)
		}
		return 0
	}
	currentIsHKMOTW := manualNow != "" && !opts.AllowRestrictedRegions && IsHKMOTWNodeName(manualNow)

	if opts.GroupName != "" && (targetGroup == "" || !isProxyGroupType(targetGroupType)) {
		fmt.Fprintln(os.Stderr, "[错误] 指定的代理组不存在，请使用 --list-groups 查看可用分组。")
		return 2
	}
	scopeToGroup := opts.GroupName != "" || (opts.AutoSwitch && !useStandalone && targetGroup != "")
	var scopedMembers map[string]bool
	if scopeToGroup {
		scopedMembers = groupMemberSet(pxData, targetGroup)
	}

	var nodes []*NodeResult
	excludedHKMOTWCount := 0
	for name, info := range pxData.Proxies {
		if skipProxyTypes[info.Type] {
			continue
		}
		if scopeToGroup && !scopedMembers[name] {
			continue
		}
		if opts.ExcludeRe != nil && opts.ExcludeRe.MatchString(name) {
			continue
		}
		if !opts.AllowRestrictedRegions && IsHKMOTWNodeName(name) {
			excludedHKMOTWCount++
			continue
		}
		if opts.FilterRe != nil && !opts.FilterRe.MatchString(name) {
			continue
		}
		nodes = append(nodes, NewNodeResult(name, info.Type))
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

	regionTip := ""
	if !opts.AllowRestrictedRegions {
		regionTip = fmt.Sprintf("（已排除港澳台节点 %d 个）", excludedHKMOTWCount)
	}
	if scopeToGroup {
		fmt.Fprintf(os.Stderr, "正在初筛代理组 [%s] 中的 %d 个节点连通性与延迟%s...\n", targetGroup, len(nodes), regionTip)
	} else {
		fmt.Fprintf(os.Stderr, "正在初筛 %d 个节点连通性与延迟%s...\n", len(nodes), regionTip)
	}

	concurrency := opts.Workers
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var doneCount atomic.Int64
	showTTYProgress := isTerminalFile(os.Stderr)
initialLoop:
	for _, n := range nodes {
		select {
		case <-ctx.Done():
			break initialLoop
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(node *NodeResult) {
			defer wg.Done()
			defer func() { <-sem }()
			node.InitialDelay = cli.ProbeDelayOnce(ctx, node.Name, opts.TimeoutMs, opts.DelayURL)
			if showTTYProgress {
				cur := doneCount.Add(1)
				fmt.Fprintf(os.Stderr, "\r正在初筛节点 [%d/%d]...", cur, len(nodes))
			}
		}(n)
	}
	wg.Wait()
	if showTTYProgress {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}

	if ctx.Err() != nil {
		return 130
	}

	var reachable []*NodeResult
	for _, n := range nodes {
		if n.InitialDelay != nil {
			reachable = append(reachable, n)
		}
	}
	sort.Slice(reachable, func(i, j int) bool {
		if *reachable[i].InitialDelay != *reachable[j].InitialDelay {
			return *reachable[i].InitialDelay < *reachable[j].InitialDelay
		}
		return reachable[i].Name < reachable[j].Name
	})

	limit := opts.TopN
	if limit < 1 {
		limit = 1
	}
	if limit > len(reachable) {
		limit = len(reachable)
	}
	candidates := reachable[:limit:limit]
	var current *NodeResult
	if opts.Watch != nil && opts.AutoSwitch && !useStandalone {
		for _, n := range nodes {
			if n.Name == manualNow {
				current = n
				break
			}
		}
		// 单独复核当前节点，避免它落在 Top N 之外时无法判断是否需要立即故障切换。
		for _, n := range reachable[limit:] {
			if n == current {
				candidates = append(candidates, current)
				break
			}
		}
	}

	if len(candidates) > 0 && opts.Rounds > 0 {
		fmt.Fprintf(os.Stderr, "正在对 %d 个候选节点执行 %d 轮并发稳定性测速...\n", len(candidates), opts.Rounds)
		var rwg sync.WaitGroup
	roundNodeLoop:
		for _, c := range candidates {
			select {
			case <-ctx.Done():
				break roundNodeLoop
			case sem <- struct{}{}:
			}
			rwg.Add(1)
			go func(node *NodeResult) {
				defer rwg.Done()
				defer func() { <-sem }()
				for r := 0; r < opts.Rounds; r++ {
					if ctx.Err() != nil {
						return
					}
					if r > 0 {
						select {
						case <-ctx.Done():
							return
						case <-time.After(100 * time.Millisecond):
						}
					}
					d := cli.ProbeDelayOnce(ctx, node.Name, opts.TimeoutMs, opts.DelayURL)
					node.RoundDelays = append(node.RoundDelays, d)
				}
			}(c)
		}
		rwg.Wait()
	}

	// 若第一阶段启动了独立控制器，进入第二阶段前先释放，避免端口与内存占用叠加
	if cleanupCtrl != nil {
		cleanupCtrl()
		cleanupCtrl = nil
	}

	if ctx.Err() != nil {
		return 130
	}

	if len(candidates) > 0 && !opts.SkipHTTP {
		resolvedBin, binErr := EnsureMihomoBinary(ctx, mihomoBin, !opts.NoAutoDownload, opts.SubProxy)
		if binErr != nil {
			fmt.Fprintf(os.Stderr, "[警告] %v，跳过真实出口 IP 与 HTTP 探测。\n", binErr)
			for _, c := range candidates {
				c.IPCheck = "UNVERIFIED"
			}
		} else {
			mihomoBin = resolvedBin
			fmt.Fprintln(os.Stderr, "正在通过临时隔离实例并发验证真实出口 IP、地区合规与可用服务...")
			RunIsolatedHTTPProbes(
				ctx,
				candidates,
				proxyDefs,
				resolveMmdbPath(opts.MmdbPath, opts.ConfigPath),
				mihomoBin,
				time.Duration(opts.HTTPTimeout)*time.Second,
				concurrency,
				opts.AllowRestrictedRegions,
				opts.DNSServers,
				opts.Services,
				opts.SpeedTest,
			)
		}
	} else if len(candidates) > 0 && opts.SkipHTTP {
		for _, c := range candidates {
			c.IPCheck = "SKIP"
		}
	}

	if ctx.Err() != nil {
		return 130
	}

	sortCandidates(candidates, opts.SkipHTTP, opts.Services)

	var exportedPath string
	var exportedCount int
	if opts.ExportPath != "" {
		if opts.SkipHTTP {
			fmt.Fprintln(os.Stderr, "[警告] 已启用 --skip-http，未校验出口合规，跳过 --export 导出。")
		} else {
			cnt, expErr := exportCompliantProxiesYAML(opts.ExportPath, candidates, proxyDefs)
			if expErr != nil {
				fmt.Fprintf(os.Stderr, "[警告] 导出合规节点失败: %v\n", expErr)
			} else {
				exportedPath = opts.ExportPath
				exportedCount = cnt
			}
		}
	}

	var switchedTo, switchErr, switchNote string
	var switchAlreadyCurrent bool
	best := RecommendBestNode(candidates, opts.Services)
	if opts.AutoSwitch {
		switch {
		case opts.SkipHTTP:
			switchErr = "已跳过出口校验，保留当前节点"
		case useStandalone:
			switchErr = "独立内核模式没有运行中的外部控制器"
		case targetGroup == "":
			switchErr = "未找到可用的 Selector 代理组"
		case targetGroupType != "Selector":
			switchErr = fmt.Sprintf("代理组 [%s] 类型为 %s，仅 Selector 类型支持切换", targetGroup, targetGroupType)
		case best == nil:
			switchNote = "目标代理组中没有同时满足出口与所选服务要求的候选，保留当前节点"
		case best.Name == manualNow:
			switchedTo, switchAlreadyCurrent = best.Name, true
		default:
			unavailable := currentIsHKMOTW || (current != nil && (current.InitialDelay == nil ||
				strings.HasPrefix(current.IPCheck, "FAIL(") || (current.IPOK && !opts.Services.passed(current))))
			if opts.Watch != nil {
				switchNote = opts.Watch.observe(targetGroup, manualNow, best.Name, unavailable)
			}
			if switchNote == "" {
				switched, err := cli.selectIfCurrent(ctx, targetGroup, manualNow, best.Name)
				if err != nil {
					switchErr = err.Error()
				} else if !switched {
					switchNote = "测速期间代理组的选择或成员已变更，保留控制器当前选择"
					if opts.Watch != nil {
						opts.Watch.reset()
					}
				} else {
					switchedTo = best.Name
				}
			}
		}
		if opts.Watch != nil && (best == nil || switchedTo != "" || switchErr != "") {
			opts.Watch.reset()
		}
	}

	report := ReportParams{
		ModeLabel:            modeLabel,
		TargetGroup:          targetGroup,
		Groups:               groups,
		CurrentNode:          manualNow,
		CurrentIsHKMOTW:      currentIsHKMOTW,
		TotalNodes:           len(nodes),
		ExcludedHKMOTWCount:  excludedHKMOTWCount,
		ReachableCount:       len(reachable),
		Results:              candidates,
		ShowIP:               opts.DisplayIP,
		SkipHTTP:             opts.SkipHTTP,
		Services:             opts.Services,
		SpeedTest:            opts.SpeedTest,
		SwitchedTo:           switchedTo,
		SwitchAlreadyCurrent: switchAlreadyCurrent,
		SwitchError:          switchErr,
		SwitchNote:           switchNote,
		ExportedPath:         exportedPath,
		ExportedCount:        exportedCount,
	}
	if opts.JSONOut {
		if err := PrintJSON(report); err != nil {
			fmt.Fprintf(os.Stderr, "[错误] 输出 JSON 失败: %v\n", err)
			return 1
		}
	} else {
		PrintReport(report)
	}
	return 0
}

func candidateLess(a, b *NodeResult, skipHTTP bool, services ProbeServices) bool {
	if !skipHTTP {
		if a.IPOK != b.IPOK {
			return a.IPOK
		}
		if readyA, readyB := services.passed(a), services.passed(b); readyA != readyB {
			return readyA
		}
	}
	if aRate, bRate := a.SuccessRate(), b.SuccessRate(); aRate != bRate {
		return aRate > bRate
	}
	avgA, okA := a.AvgDelay()
	avgB, okB := b.AvgDelay()
	if okA != okB {
		return okA
	}
	if avgA != avgB {
		return avgA < avgB
	}
	jitterA, _ := a.Jitter()
	jitterB, _ := b.Jitter()
	if jitterA != jitterB {
		return jitterA < jitterB
	}
	return a.Name < b.Name
}

func sortCandidates(candidates []*NodeResult, skipHTTP bool, services ProbeServices) {
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidateLess(candidates[i], candidates[j], skipHTTP, services)
	})
}

type watchSwitchState struct {
	required               int
	group, current, winner string
	wins                   int
}

func (s *watchSwitchState) reset() {
	s.group, s.current, s.winner, s.wins = "", "", "", 0
}

// observe 在当前节点仍可用时累计连续胜出轮数。控制组、当前节点或胜者改变时重新计数。
func (s *watchSwitchState) observe(group, current, winner string, unavailable bool) string {
	if unavailable {
		return ""
	}
	if s.group != group || s.current != current || s.winner != winner {
		s.group, s.current, s.winner, s.wins = group, current, winner, 0
	}
	s.wins++
	if s.wins >= s.required {
		return ""
	}
	return fmt.Sprintf("候选 %s 连续胜出 %d/%d 轮，本轮保留当前节点", winner, s.wins, s.required)
}
