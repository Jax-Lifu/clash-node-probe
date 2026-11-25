package main

import (
	"context"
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
		subSources     stringSliceFlag
		standalone     = flag.Bool("standalone", false, "强制使用临时隔离 mihomo 内核完成全部测速（Windows 默认自动启用）")
		configPath     = flag.String("config", defaultConfig, "Clash YAML 或 Base64/URI 订阅文件路径")
		mmdbPath       = flag.String("mmdb", "", "MaxMind Country.mmdb 路径（默认自动读取配置同目录）")
		mihomoBin      = flag.String("mihomo-bin", defaultMihomoBinPath(), "verge-mihomo / mihomo 可执行文件路径")
		noAutoDownload = flag.Bool("no-auto-download", false, "未找到 mihomo 内核时禁止自动下载")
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
		showIP         = flag.Bool("show-ip", true, "在输出表格中显示真实出口 IP（默认开启）")
		hideIP         = flag.Bool("hide-ip", false, "在输出表格中隐藏真实出口 IP 列")
		jsonOut        = flag.Bool("json", false, "以 JSON 格式输出结果")
	)
	flag.Var(&subSources, "sub", "订阅 URL 或本地文件（可重复传入多次，支持 Clash YAML 与 Base64/明文 vless/vmess/ss/trojan/hy2）")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintf(out, "clash-node-probe %s - Clash / Mihomo 节点连通性、真实出口 IP 与服务可用性探测工具\n\n", AppVersion)
		fmt.Fprintln(out, "用法:")
		fmt.Fprintln(out, "  clash-node-probe [flags]")
		fmt.Fprintln(out, "  clash-node-probe update [--repo owner/repo] [--proxy url] [--check] [--force]")
		fmt.Fprintln(out, "  clash-node-probe version")
		fmt.Fprintln(out, "\n常用示例:")
		fmt.Fprintln(out, "  clash-node-probe                                     # 自动连接本机 Clash Verge 或本地配置测速")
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 加载节点定义（支持多 --sub URL/本地文件合并，兼容 Clash YAML 与 Base64/明文 URI 订阅）
	proxyDefs := make(map[string]map[string]any)
	if len(subSources) > 0 {
		for idx, src := range subSources {
			var raw []byte
			if strings.HasPrefix(strings.ToLower(src), "http://") || strings.HasPrefix(strings.ToLower(src), "https://") {
				fmt.Fprintf(os.Stderr, "正在下载订阅 [%d/%d]...\n", idx+1, len(subSources))
				raw, err = fetchSubscriptionYAML(ctx, src, 20*time.Second)
				if err != nil {
					fmt.Fprintf(os.Stderr, "[警告] 订阅 [%d/%d] 下载失败: %v\n", idx+1, len(subSources), err)
					continue
				}
			} else {
				fmt.Fprintf(os.Stderr, "正在读取本地订阅文件 [%d/%d]: %s...\n", idx+1, len(subSources), src)
				raw, err = os.ReadFile(src)
				if err != nil {
					fmt.Fprintf(os.Stderr, "[警告] 读取文件 %s 失败: %v\n", src, err)
					continue
				}
			}
			parsed, parseErr := ParseProxyDefinitions(raw)
			if parseErr != nil {
				fmt.Fprintf(os.Stderr, "[警告] 解析订阅 [%d/%d] 失败: %v\n", idx+1, len(subSources), parseErr)
				continue
			}
			fmt.Fprintf(os.Stderr, "已从源 [%d/%d] 解析出 %d 个节点。\n", idx+1, len(subSources), len(parsed))
			MergeProxyDefinitions(proxyDefs, parsed)
		}
		if len(proxyDefs) == 0 {
			fmt.Fprintln(os.Stderr, "[错误] 所有传入的 --sub 源均未解析出有效节点。")
			return 1
		}
		*standalone = true
	} else {
		raw, readErr := os.ReadFile(*configPath)
		if readErr != nil {
			if configExplicit {
				fmt.Fprintf(os.Stderr, "[警告] 读取 --config (%s) 失败: %v\n", *configPath, readErr)
			}
		} else if parsed, parseErr := ParseProxyDefinitions(raw); parseErr != nil {
			if configExplicit {
				fmt.Fprintf(os.Stderr, "[警告] 解析 --config (%s) 失败: %v\n", *configPath, parseErr)
			}
		} else {
			proxyDefs = parsed
		}
	}

	var (
		cli           *MihomoClient
		pxData        *proxiesResponse
		cleanupCtrl   func()
		modeLabel     string
		useStandalone = *standalone || (*controller == "" && *socketPath == "")
	)

	if !useStandalone {
		cli, err = NewMihomoClient(*socketPath, *controller, *secret)
		if err == nil {
			pxData, err = cli.FetchProxies(ctx)
		}
		if err != nil {
			// 自动回退到独立临时 mihomo 内核模式（兼容 Clash Verge 未启动、无 Socket 或 Windows 环境）
			if len(proxyDefs) > 0 {
				fmt.Fprintf(os.Stderr, "[提示] 控制接口不可用 (%v)，自动切换为独立隔离 mihomo 内核模式...\n", err)
				useStandalone = true
			} else {
				target := *socketPath
				if *controller != "" {
					target = *controller
				}
				fmt.Fprintf(os.Stderr, "[错误] 无法连接控制接口 (%s): %v，且未读取到有效节点配置 (%s)\n", target, err, *configPath)
				return 1
			}
		} else {
			if *controller != "" {
				modeLabel = "外部控制接口"
			} else {
				modeLabel = "Clash Verge 控制接口"
			}
		}
	}

	if useStandalone {
		if len(proxyDefs) == 0 {
			fmt.Fprintf(os.Stderr, "[错误] 独立模式未找到有效代理节点配置，请检查 --config (%s) 或使用 --sub 传入订阅链接。\n", *configPath)
			return 1
		}
		resolvedBin, binErr := EnsureMihomoBinary(ctx, *mihomoBin, !*noAutoDownload)
		if binErr != nil {
			fmt.Fprintf(os.Stderr, "[错误] %v\n", binErr)
			return 1
		}
		*mihomoBin = resolvedBin
		fmt.Fprintln(os.Stderr, "正在启动临时隔离 mihomo 内核进行初筛测速...")
		cli, cleanupCtrl, err = StartStandaloneController(ctx, *mihomoBin, proxyDefs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] %v\n", err)
			return 1
		}
		defer cleanupCtrl()
		pxData, err = cli.FetchProxies(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[错误] 从独立内核获取节点列表失败: %v\n", err)
			return 1
		}
		if len(subSources) > 0 {
			modeLabel = fmt.Sprintf("独立订阅模式 (%d 个源)", len(subSources))
		} else {
			modeLabel = "独立隔离内核模式"
		}
	}

	var manualNow string
	for _, groupName := range []string{"🔰 手动选择", "Proxy", "PROXY", "节点选择"} {
		if g, ok := pxData.Proxies[groupName]; ok && g.Now != "" {
			manualNow = g.Now
			break
		}
	}
	currentIsHKMOTW := manualNow != "" && !allowRestrictedRegions && IsHKMOTWNodeName(manualNow)

	var nodes []*NodeResult
	excludedHKMOTWCount := 0
	for name, info := range pxData.Proxies {
		if skipProxyTypes[info.Type] {
			continue
		}
		if excludeRe != nil && excludeRe.MatchString(name) {
			continue
		}
		if !allowRestrictedRegions && IsHKMOTWNodeName(name) {
			excludedHKMOTWCount++
			continue
		}
		if filterRe != nil && !filterRe.MatchString(name) {
			continue
		}
		nodes = append(nodes, NewNodeResult(name, info.Type))
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

	if len(nodes) == 0 {
		fmt.Fprintf(os.Stderr, "[提示] 没有符合过滤条件的节点（已排除港澳台节点 %d 个）。\n", excludedHKMOTWCount)
		return 0
	}

	regionTip := ""
	if !allowRestrictedRegions {
		regionTip = fmt.Sprintf("（已排除港澳台节点 %d 个）", excludedHKMOTWCount)
	}
	fmt.Fprintf(os.Stderr, "正在初筛 %d 个节点连通性与延迟%s...\n", len(nodes), regionTip)

	concurrency := *workers
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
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
			node.InitialDelay = cli.ProbeDelayOnce(ctx, node.Name, *timeoutMs, *delayURL)
		}(n)
	}
	wg.Wait()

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
		return *reachable[i].InitialDelay < *reachable[j].InitialDelay
	})

	limit := *topN
	if limit < 1 {
		limit = 1
	}
	if limit > len(reachable) {
		limit = len(reachable)
	}
	candidates := reachable[:limit]

	if len(candidates) > 0 && *rounds > 0 {
		fmt.Fprintf(os.Stderr, "正在对前 %d 个候选节点执行 %d 轮并发稳定性测速...\n", len(candidates), *rounds)
		for r := 0; r < *rounds; r++ {
			if ctx.Err() != nil {
				return 130
			}
			var rwg sync.WaitGroup
		roundLoop:
			for _, c := range candidates {
				select {
				case <-ctx.Done():
					break roundLoop
				case sem <- struct{}{}:
				}
				rwg.Add(1)
				go func(node *NodeResult) {
					defer rwg.Done()
					defer func() { <-sem }()
					d := cli.ProbeDelayOnce(ctx, node.Name, *timeoutMs, *delayURL)
					node.RoundDelays = append(node.RoundDelays, d)
				}(c)
			}
			rwg.Wait()
		}
	}

	// 若第一阶段启动了独立控制器，进入第二阶段前先释放，避免端口与内存占用叠加
	if cleanupCtrl != nil {
		cleanupCtrl()
		cleanupCtrl = nil
	}

	if ctx.Err() != nil {
		return 130
	}

	if len(candidates) > 0 && !*skipHTTP {
		resolvedBin, binErr := EnsureMihomoBinary(ctx, *mihomoBin, !*noAutoDownload)
		if binErr != nil {
			fmt.Fprintf(os.Stderr, "[警告] %v，跳过真实出口 IP 与 HTTP 探测。\n", binErr)
			for _, c := range candidates {
				c.IPCheck = "UNVERIFIED"
			}
		} else {
			*mihomoBin = resolvedBin
			fmt.Fprintln(os.Stderr, "正在通过临时隔离实例并发验证真实出口 IP、Google/Gemini 真实地区及 Maven Central...")
			RunIsolatedHTTPProbes(
				ctx,
				candidates,
				proxyDefs,
				resolveMmdbPath(*mmdbPath, *configPath),
				*mihomoBin,
				time.Duration(*httpTimeout)*time.Second,
				concurrency,
				allowRestrictedRegions,
			)
		}
	} else if len(candidates) > 0 && *skipHTTP {
		for _, c := range candidates {
			c.IPCheck = "SKIP"
		}
	}

	if ctx.Err() != nil {
		return 130
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		aPass := a.IPOK || *skipHTTP
		bPass := b.IPOK || *skipHTTP
		if aPass != bPass {
			return aPass
		}
		aStable := a.SuccessRate() == 1.0
		bStable := b.SuccessRate() == 1.0
		if aStable != bStable {
			return aStable
		}
		aAvg, aOK := a.AvgDelay()
		if !aOK {
			aAvg = 99999
		}
		bAvg, bOK := b.AvgDelay()
		if !bOK {
			bAvg = 99999
		}
		return aAvg < bAvg
	})

	report := ReportParams{
		ModeLabel:           modeLabel,
		CurrentNode:         manualNow,
		CurrentIsHKMOTW:     currentIsHKMOTW,
		TotalNodes:          len(nodes),
		ExcludedHKMOTWCount: excludedHKMOTWCount,
		ReachableCount:      len(reachable),
		Results:             candidates,
		ShowIP:              displayIP,
		SkipHTTP:            *skipHTTP,
	}
	if *jsonOut {
		if err := PrintJSON(report); err != nil {
			fmt.Fprintf(os.Stderr, "[错误] 输出 JSON 失败: %v\n", err)
			return 1
		}
	} else {
		PrintReport(report)
	}
	return 0
}
