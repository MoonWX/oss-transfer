package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"time"
)

type globalOptions struct {
	host string
	// fallbackHost marks the default address used when no Master was
	// given, configured or found on this computer.
	fallbackHost                 bool
	json, verbose, help, version bool
	watch                        time.Duration
	args                         []string
}

func parseGlobals(args []string) (globalOptions, error) {
	o := globalOptions{host: os.Getenv("OSS_TRANSFER_MASTER_SERVER")}
	if len(args) == 1 && args[0] == "-v" {
		o.version = true
		return o, nil
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			o.args = append(o.args, args[i:]...)
			break
		}
		name, value, equals := strings.Cut(arg, "=")
		// An update target version belongs to that command; the standalone
		// --version flag still prints this CLI's build information.
		if name == "--version" && len(o.args) > 0 && o.args[0] == "update" {
			o.args = append(o.args, arg)
			if !equals && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
				o.args = append(o.args, args[i])
			}
			continue
		}
		switch name {
		case "--host", "--watch", "--lang":
			if !equals {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return o, cliErrorf("%s 缺少值", name)
				}
				i++
				value = args[i]
			}
			if name == "--lang" {
				continue
			} else if name == "--host" {
				if value == "" {
					return o, cliErrorf("--host 缺少值")
				}
				o.host = value
			} else {
				duration, err := time.ParseDuration(value)
				if err != nil {
					seconds, e := strconv.Atoi(value)
					if e != nil || seconds < 1 || seconds > 3600 {
						return o, cliErrorf("--watch 请输入 1–3600 秒，如 1 或 5s")
					}
					duration = time.Duration(seconds) * time.Second
				}
				if duration < time.Second || duration > time.Hour || duration%time.Second != 0 {
					return o, cliErrorf("--watch 必须为 1–3600 整数秒")
				}
				o.watch = duration
			}
		case "--json", "--verbose", "-v", "--help", "-h", "--version":
			if equals {
				return o, cliErrorf("%s 不接受值", name)
			}
			switch name {
			case "--json":
				o.json = true
			case "--verbose", "-v":
				o.verbose = true
			case "--help", "-h":
				o.help = true
			case "--version":
				o.version = true
			}
		default:
			o.args = append(o.args, arg)
		}
	}
	// Offline commands must work before a Master has published its local
	// connection, including while repairing a partial installation.
	if len(o.args) > 0 && (o.args[0] == "config" || o.args[0] == "queue") {
		return o, nil
	}
	if o.version || o.help || len(o.args) == 0 || o.args[0] == "help" {
		return o, nil
	}
	if o.host == "" {
		var err error
		o.host, o.fallbackHost, err = discoverMaster()
		if err != nil {
			return o, err
		}
	}
	parsed, err := url.Parse(o.host)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.Trim(parsed.Path, "/") != "" {
		return o, cliErrorf("--host 必须是服务 origin，例如 http://10.0.0.10:1685")
	}
	o.host = strings.TrimRight(o.host, "/")
	return o, nil
}
func runCLI(args []string, input io.Reader, output, errors io.Writer) int {
	language, localeErr := resolveCLILocale(args)
	output = &cliLocaleWriter{Writer: output, locale: language}
	errors = &cliLocaleWriter{Writer: errors, locale: language}
	if localeErr != nil {
		fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, localeErr))
		return 2
	}
	options, err := parseGlobals(args)
	if err != nil {
		fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, err))
		return 2
	}
	if options.version {
		if options.json {
			json.NewEncoder(output).Encode(map[string]string{"version": version, "branch": branch, "commit": commit, "buildTime": buildTime})
		} else {
			fmt.Fprintf(output, "OSS Transfer CLI %s\n", cliVersionText(version))
			if branch == "" || branch == "unknown" {
				// Builds outside a branch (a tag or detached checkout) have none.
				fmt.Fprint(output, cliTextf(output, "提交 %s · 构建于 %s\n", commit, buildTime))
			} else {
				fmt.Fprint(output, cliTextf(output, "提交 %s · 分支 %s · 构建于 %s\n", commit, branch, buildTime))
			}
		}
		return 0
	}
	if len(options.args) == 0 || options.help || options.args[0] == "help" {
		fmt.Fprint(output, helpForLocale(options.args, language))
		return 0
	}
	if options.args[0] == "config" {
		return runCLIConfig(options, output, errors)
	}
	if options.args[0] == "queue" {
		return runQueueExport(options, output, errors, queueFiles)
	}
	normalized, err := normalizeCLICommand(options.args)
	if err != nil {
		fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, err))
		return 2
	}
	if options.json && (normalized[0] == "diff-objects" || normalized[0] == "count-lines") {
		fmt.Fprintln(errors, cliText(errors, "错误: 此旧版离线辅助命令不支持 --json"))
		return 2
	}
	if options.watch > 0 && !watchable(normalized) {
		fmt.Fprintln(errors, cliText(errors, "错误: --watch 仅用于任务、节点、限速、异常和对象比对的只读查询"))
		return 2
	}
	client := NewApiClient(options.host)
	client.locale = language
	client.output = output
	client.errors = errors
	client.SetVerbose(options.verbose)
	client.machineOutput = options.json
	ctx := context.Background()
	stop := func() {}
	if normalized[0] != "diff-objects" && normalized[0] != "count-lines" && normalized[0] != "login" {
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
	}
	defer stop()
	client.requestContext = ctx
	if os.Getenv("OSS_TRANSFER_AUTH_TOKEN") == "" && normalized[0] != "login" && normalized[0] != "setup" {
		var token string
		var err error
		if normalized[0] != "logout" && normalized[0] != "change-password" {
			token, err = loadLocalCLIAuth(options.host)
		}
		if err == nil && token == "" {
			token, err = loadSession(options.host)
		}
		if err != nil {
			if normalized[0] == "logout" && len(normalized) == 1 {
				if removeErr := removeSession(options.host); removeErr == nil {
					result := map[string]interface{}{"success": true, "complete": false, "message": client.text("本机会话已删除；原会话无法读取，服务端注销未确认")}
					if options.json {
						json.NewEncoder(output).Encode(result)
					} else {
						renderCLIResult(output, result)
					}
					fmt.Fprintln(errors, cliText(errors, "提示: 本机会话已清理；服务端注销未确认。"))
					return 3
				} else {
					err = cliErrorf("本机会话读取失败，且清理失败: %w", removeErr)
				}
			}
			if options.json {
				json.NewEncoder(output).Encode(map[string]interface{}{"success": false, "error": localizedCLIError(language, err)})
			}
			fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, err))
			return 1
		}
		if token != "" {
			client.SetAuthToken(token)
		}
	}
	// reached marks a watch that has had an answer from the Master; from then
	// on a Master that stops answering is most likely restarting, not
	// misconfigured, and the watch keeps polling for a while.
	reached := false
	var unreachableSince time.Time
	var monitor taskMonitor
	for {
		result, callErr := dispatchCLI(client, normalized, input, options.host)
		if options.watch > 0 && reached && callErr != nil && ctx.Err() == nil && masterUnreachable(callErr) {
			monitor = taskMonitor{}
			now := watchNow()
			if unreachableSince.IsZero() {
				unreachableSince = now
			}
			if now.Sub(unreachableSince) < watchReconnectLimit {
				if options.json {
					json.NewEncoder(output).Encode(map[string]interface{}{"success": false, "error": localizedCLIError(language, callErr), "retrying": true})
				}
				fmt.Fprintf(errors, cliText(errors, "提示: 暂时无法连接 Master（%s）：%s。Master 可能正在重启或更新；%s 后重试，按 Ctrl+C 停止。\n"), safeCLIText(options.host), localizedCLIError(language, callErr), options.watch)
				if !watchWait(ctx, options.watch) {
					return 130
				}
				continue
			}
		}
		if callErr == nil {
			reached, unreachableSince = true, time.Time{}
		}
		if options.json {
			if result == nil {
				result = map[string]interface{}{}
			}
			if callErr != nil {
				result["success"] = false
				result["error"] = localizedCLIError(language, callErr)
			}
			encoder := json.NewEncoder(output)
			if options.watch == 0 {
				encoder.SetIndent("", "  ")
			}
			if err := encoder.Encode(sanitizeOutput(withoutHumanFields(result))); err != nil {
				fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, err))
				return 1
			}
		} else if result[cliCompactListKey] == true && options.watch > 0 && callErr == nil {
			monitor.render(output, result, !options.verbose && !incompleteResult(result))
		} else if result != nil && !(callErr != nil && errorEnvelopeOnly(result)) {
			if options.watch > 0 {
				fmt.Fprintln(output, time.Now().Format("2006-01-02 15:04:05"))
			}
			if !renderComparisonResult(output, normalized, result, callErr) && !renderCLISummary(output, result) {
				if shown := humanErrorResult(result, callErr, language); shown != nil {
					renderCLIResult(output, shown)
				}
			}
		}
		if !options.json && callErr == nil {
			renderErrorDetail(errors, result, options.verbose, false)
		}
		if callErr != nil {
			fmt.Fprintln(errors, cliText(errors, "错误:"), localizedCLIError(language, callErr))
			for _, hint := range cliErrorHints(callErr, options.fallbackHost) {
				if hint == cliMasterUnreachableHint {
					fmt.Fprintf(errors, cliText(errors, hint)+"\n", safeCLIText(options.host))
					continue
				}
				fmt.Fprintln(errors, cliText(errors, hint))
			}
			// The raw detail, or where to find it, follows the error.
			if !options.json {
				renderErrorDetail(errors, result, options.verbose, true)
			}
			if ctx.Err() != nil {
				return 130
			}
			if commandLineError(client, normalized, callErr) {
				return 2
			}
			// A rejected session or permission is a failure, not a partial
			// answer.
			if !cliAuthFailure(callErr) && incompleteResult(result) {
				return 3
			}
			return 1
		}
		partial := incompleteResult(result)
		if partial && !storageSyncPending(result) {
			fmt.Fprintln(errors, cliText(errors, "提示: 返回不完整，当前结果不代表全量。"))
			renderIncomplete(errors, result)
		}
		if options.watch == 0 {
			if partial {
				return 3
			}
			return 0
		}
		if !watchWait(ctx, options.watch) {
			return 130
		}
	}
}

// watchReconnectLimit bounds how long a watch keeps polling a Master that
// stopped answering after the watch had reached it. An online update stops
// the Master to back up its database, replaces it and starts it again; the
// installer may take 15 minutes, and 5 more to roll back.
const watchReconnectLimit = 30 * time.Minute

var (
	watchNow = time.Now
	// watchWait waits for the next poll; it reports false when the user
	// interrupts the watch.
	watchWait = func(ctx context.Context, interval time.Duration) bool {
		timer := time.NewTimer(interval)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	}
)

// masterUnreachable reports a request that got no answer from the Master:
// the connection was refused, reset, closed or timed out, the name did not
// resolve, or a proxy in front of the Master answered 502, 503 or 504 for it.
// The Master's own answer, even an error status, is not such a failure.
func masterUnreachable(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var answered *apiHTTPError
	if errors.As(err, &answered) {
		return answered.gateway
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// errorEnvelopeOnly reports whether a failed response carries nothing but its
// message, which the error line already shows.
func errorEnvelopeOnly(result map[string]interface{}) bool {
	for key := range result {
		switch key {
		case "success", "message", "error", "code", "detail", "reasonCode", "pathStyleHint":
		default:
			return false
		}
	}
	return true
}

// renderErrorDetail shows the raw storage error behind a short message with
// --verbose, and otherwise says where to find it.
func renderErrorDetail(out io.Writer, result map[string]interface{}, verbose, failed bool) {
	key := "warningDetail"
	if failed {
		key = "detail"
	}
	detail := getString(result, key)
	if detail == "" {
		return
	}
	if verbose {
		fmt.Fprintln(out, cliText(out, "详情:"), safeCLIText(detail))
	} else if failed {
		fmt.Fprintln(out, cliText(out, "提示: 使用 --verbose 查看原始错误信息。"))
	}
}

func watchable(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "task":
		switch args[1] {
		case "list", "show", "children", "trash", "progress", "cleanup-status":
			return true
		case "bandwidth", "limits", "nodes":
			return len(args) == 3
		}
	case "node", "agent":
		return args[1] == "list" || args[1] == "show" || args[1] == "details" || args[0] == "agent" && args[1] == "invite-status" || (args[0] == "node" && args[1] == "network" && len(args) == 2)
	case "update":
		return args[1] == "status"
	case "backup":
		return args[1] == "list"
	case "setup":
		return args[1] == "status"
	case "limit":
		return args[1] == "list" || args[1] == "history" || args[1] == "adjustment"
	case "exceptions":
		return args[1] == "list"
	case "object":
		return args[1] == "list" || args[1] == "status"
	}
	return false
}
func dispatchCLI(client *ApiClient, args []string, input io.Reader, host string) (map[string]interface{}, error) {
	switch args[0] {
	case "setup":
		return runSetupCommand(client, args[1:], input)
	case "task":
		return runTaskCommand(client, args[1:])
	case "update", "backup":
		return runMaintenanceCommand(client, args[0], args[1:])
	case "node", "agent", "storage", "limit", "exceptions", "object":
		return runAdminCommand(client, args[0], args[1:])
	case "login", "logout", "whoami", "change-password":
		return runAuthCommand(client, args[0], args[1:], input, host)
	case "diff-objects":
		return nil, cmdDiffObjects(args[1:], client.output)
	case "count-lines":
		return nil, cmdCountLines(args[1:], client.output)
	case "import-inventory":
		return runInventoryImport(client, args[1:])
	default:
		return nil, cliUsageErrorf("未知命令 %q；使用 --help 查看用法", args[0])
	}
}

// Keep commonly used names while routing actions through the same parent-task API as WebUI.
func normalizeCLICommand(args []string) ([]string, error) {
	if len(args) == 0 {
		return args, nil
	}
	command, rest := args[0], append([]string{}, args[1:]...)
	replacements := map[string]string{"--dateAfter": "--date-after", "--dateBefore": "--date-before", "--taskIndex": "--task-id"}
	for i, arg := range rest {
		key, value, hasValue := strings.Cut(arg, "=")
		if renamed, ok := replacements[key]; ok {
			rest[i] = renamed
			if hasValue {
				rest[i] += "=" + value
			}
		}
	}
	aliases := map[string][]string{
		"list-task": {"task", "list"}, "status": {"task", "list"}, "show-task": {"task", "show"}, "stop": {"task", "stop"}, "resume": {"task", "resume"}, "start": {"task", "start"}, "retry": {"task", "retry"}, "delete-task": {"task", "delete"}, "clear": {"task", "delete"}, "list-deleted": {"task", "trash"}, "permanent-delete": {"task", "purge"}, "export-report": {"task", "report"},
		"list-worker": {"node", "list"}, "worker-status": {"node", "list"}, "list-rate-limit": {"limit", "list"}, "rate-limit": {"limit", "list"}, "list-rate-limit-history": {"limit", "history"}, "rate-limit-history": {"limit", "history"}, "list-s3-config": {"storage", "list"}, "remove-s3-config": {"storage", "remove"},
		"list-failed-objs": {"exceptions", "list", "failed"}, "failed": {"exceptions", "list", "failed"}, "list-fallback-objs": {"exceptions", "list", "fallback"}, "fallback": {"exceptions", "list", "fallback"}, "delete-failed-objs": {"exceptions", "clear", "failed", "--all"}, "clear-failed": {"exceptions", "clear", "failed", "--all"}, "delete-fallback-objs": {"exceptions", "clear", "fallback", "--all"}, "clear-fallback": {"exceptions", "clear", "fallback", "--all"},
		"add-task": {"task", "create", "oss-to-oss"}, "import-tasks": {"task", "import-legacy"},
	}
	if command == "set-s3-config" {
		return nil, cliErrorf("请使用 storage add/update；凭据通过 --access-key-env/--secret-key-env 或文件读取，避免出现在命令历史中")
	}
	if command == "set-rate-limit" {
		if len(rest) < 2 || len(rest) > 3 {
			return nil, cliErrorf("用法: set-rate-limit <list|put|head|bandwidth> <值> [IP]")
		}
		kind, value := rest[0], rest[1]
		converted := []string{"limit", "set", kind, value}
		if kind == "bandwidth" {
			unit := "bps"
			if len(value) > 0 {
				switch strings.ToUpper(value[len(value)-1:]) {
				case "K":
					unit = "Kbps"
					value = value[:len(value)-1]
				case "M":
					unit = "Mbps"
					value = value[:len(value)-1]
				case "G":
					unit = "Gbps"
					value = value[:len(value)-1]
				}
			}
			converted[3] = value
			converted = append(converted, "--unit", unit)
		}
		if value == "0" {
			converted[3] = "unlimited"
		}
		if len(rest) == 3 {
			converted = append(converted, "--worker", rest[2])
		} else {
			converted = append(converted, "--all")
		}
		return converted, nil
	}
	if command == "list-rate-limit-history" || command == "rate-limit-history" {
		if len(rest) == 1 && !strings.HasPrefix(rest[0], "-") {
			rest = []string{"--limit", rest[0]}
		}
	}
	if command == "list-deleted" {
		if len(rest) == 1 && (rest[0] == "-a" || rest[0] == "--all") {
			rest = nil
		}
	}
	if prefix, ok := aliases[command]; ok {
		return append(prefix, rest...), nil
	}
	return args, nil
}
func sanitizeOutput(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		copy := map[string]interface{}{}
		for k, item := range v {
			key := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(k, "_", ""), "-", ""))
			if key == "mustchangepassword" {
				if flag, ok := item.(bool); ok {
					copy[k] = flag
					continue
				}
			}
			if strings.Contains(key, "password") || key == "secretkey" || key == "accesskey" || key == "internaltoken" || key == "sessiontoken" || key == "token" {
				copy[k] = "***"
			} else {
				copy[k] = sanitizeOutput(item)
			}
		}
		return copy
	case []map[string]interface{}:
		list := []interface{}{}
		for _, item := range v {
			list = append(list, sanitizeOutput(item))
		}
		return list
	case []interface{}:
		list := make([]interface{}, len(v))
		for i, item := range v {
			list[i] = sanitizeOutput(item)
		}
		return list
	default:
		return value
	}
}
func safeCLIText(value interface{}) string {
	s := fmt.Sprint(value)
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
}
func renderCLIResult(out io.Writer, result map[string]interface{}) {
	data := responseData(result)
	if renderTaskCleanupAdmission(out, data) {
		return
	}
	if outcome := getString(data, "outcome"); outcome != "" {
		message := map[string]string{
			"STARTED":          "子任务已恢复。",
			"ALREADY_RUNNING":  "子任务已在执行。",
			"WAITING_CAPACITY": "节点并发已满，有空位后会自动恢复。",
		}[outcome]
		if message != "" {
			fmt.Fprintln(out, cliText(out, message))
			return
		}
	}
	// Task limits list their execution nodes too: match them before the node table.
	if renderTaskReportResult(out, result) || renderMaintenanceResult(out, result) || renderTaskRuntimeResult(out, result) || renderTaskNodesResult(out, result) || renderTaskLimitsResult(out, result) {
		return
	}
	if renderAdminTable(out, result, data) {
		return
	}
	if rows, ok := data["recycledTasks"]; ok {
		renderTaskRows(out, objectList(rows), false)
		fmt.Fprint(out, cliTextf(out, "显示 %d 条回收站记录\n", len(objectList(rows))))
		renderTaskHistoryPage(out, data, "trash")
		renderCLIAdminMessage(out, result)
		return
	}
	if value, ok := data["tasks"]; ok {
		tasks := objectList(value)
		if result[cliCompactListKey] == true {
			renderCompactTasks(out, tasks)
		} else {
			renderTaskRows(out, tasks, false)
		}
		fmt.Fprint(out, cliTextf(out, "显示 %d 个主任务\n", len(tasks)))
		renderTaskHistoryPage(out, data, "list")
		if msg := getString(data, "message"); msg != "" {
			fmt.Fprintln(out, safeCLIText(msg))
		}
		return
	}
	if task, ok := result["task"].(map[string]interface{}); ok {
		if child, ok := result["child"].(map[string]interface{}); ok {
			fmt.Fprintf(out, cliText(out, "子任务 #%s\n"), getString(child, "childTaskId"))
			renderTaskDetail(out, child)
		} else {
			fmt.Fprintf(out, cliText(out, "任务 #%d\n"), getInt(task, "taskIndex"))
			renderTaskDetail(out, task)
			if children, ok := result["children"]; ok {
				fmt.Fprintln(out, cliText(out, "子任务"))
				renderTaskRows(out, objectList(children), true)
				renderSubtaskPage(out, result)
			}
		}
		return
	}
	if children, ok := result["children"]; ok {
		renderTaskRows(out, objectList(children), true)
		renderSubtaskPage(out, result)
		return
	}
	// Keep envelope fields such as submissionStatus and node status. Unwrapping
	// data for generic output would silently discard these operation results.
	clean, _ := sanitizeOutput(result).(map[string]interface{})
	renderFields(out, clean, "")
}

// invitationExpiry shows when a join credential expires in the local time zone.
func invitationExpiry(value string) string {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	local := parsed.Local()
	return local.Format("2006-01-02 15:04:05") + " (UTC" + local.Format("-07:00") + ")"
}

// invitationSource names where a native installer downloads its packages.
func invitationSource(out io.Writer, raw interface{}) string {
	source, _ := raw.(map[string]interface{})
	switch getString(source, "kind") {
	case "master":
		return cliText(out, "下载来源：本 Master")
	case "auto":
		// Installers since 4.1.46 try JD Cloud's internal endpoint first; the
		// Master says so, and an older Master never does.
		if getBool(source, "internalFirst") {
			return cliText(out, "下载来源：新节点能访问京东云内网地址时通过内网下载，否则按其公网 IP 所在地选择 GitHub 或京东云 OSS（会访问 cloudflare.com 和 ipinfo.io）")
		}
		return cliText(out, "下载来源：GitHub 或京东云 OSS，按新节点公网 IP 所在地自动选择（会访问 cloudflare.com 和 ipinfo.io）")
	case "release":
		return cliTextf(out, "下载来源：%s", safeCLIText(getString(source, "url")))
	}
	return ""
}

func renderAgentInvitation(out io.Writer, data map[string]interface{}) {
	if id := getString(data, "id"); id != "" {
		fmt.Fprintf(out, cliText(out, "邀请 ID: %s\n"), safeCLIText(id))
	}
	if expiry := getString(data, "expiresAt"); expiry != "" {
		fmt.Fprintf(out, cliText(out, "加入凭证仅可使用一次，有效至 %s\n"), safeCLIText(invitationExpiry(expiry)))
	}
	// Every command below, native or Docker, carries this address; only a
	// native Agent on the Master's own host can reach a loopback address.
	if master, err := url.Parse(getString(data, "joinUrl")); err == nil && loopbackHost(master.Hostname()) {
		fmt.Fprintln(out, cliText(out, "注意：Master 地址是本机回环地址，只有在 Master 主机上原生运行的 Agent 能访问。其他主机上的 Agent 请用 --master-url 指定局域网地址；Master 主机上的 Docker 容器请指定 host.docker.internal。"))
	}
	if command := getString(data, "traditionalCommand"); command != "" {
		fmt.Fprintln(out, cliText(out, "\n原生部署（Linux / macOS / FreeBSD，root 或 sudo）"))
		fmt.Fprintln(out, safeCLIText(command))
	} else if command := getString(data, "nativeCommand"); command != "" {
		fmt.Fprintln(out, cliText(out, "\n原生运行（Linux / macOS / FreeBSD）"))
		fmt.Fprintln(out, safeCLIText(command))
	}
	if command := getString(data, "windowsCommand"); command != "" {
		fmt.Fprintln(out, cliText(out, "\n原生部署（Windows PowerShell）"))
		fmt.Fprintln(out, safeCLIText(command))
	}
	if source := invitationSource(out, data["downloadSource"]); source != "" && getString(data, "traditionalCommand") != "" {
		fmt.Fprintln(out, source)
	}
	if getString(data, "dockerWindowsCommand") == "" {
		// Masters before v4.1.42 return the Linux Compose installer here.
		if command := getString(data, "dockerCommand"); command != "" {
			fmt.Fprintln(out, cliText(out, "\nDocker（可选）"))
			fmt.Fprintln(out, safeCLIText(command))
		}
		return
	}
	fmt.Fprintln(out, cliText(out, "\nDocker（macOS / Linux，无需 root）"))
	fmt.Fprintln(out, safeCLIText(getString(data, "dockerCommand")))
	fmt.Fprintln(out, cliText(out, "\nDocker（Windows PowerShell）"))
	fmt.Fprintln(out, safeCLIText(getString(data, "dockerWindowsCommand")))
	if command := getString(data, "composeCommand"); command != "" {
		fmt.Fprintln(out, cliText(out, "\nDocker Compose（Linux，root 或 sudo）"))
		fmt.Fprintln(out, safeCLIText(command))
	}
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func renderAdminTable(out io.Writer, result, data map[string]interface{}) bool {
	if buckets, ok := data["buckets"].([]interface{}); ok {
		renderStorageCheck(out, result, data, buckets)
		return true
	}
	if agentURL, ok := data["agentUrl"].(string); ok && getString(data, "publicUrl") != "" {
		if agentURL == "" {
			agentURL = getString(data, "effectiveAgentUrl")
			if agentURL == "" {
				agentURL = getString(data, "publicUrl")
			}
			agentURL += " (" + cliText(out, "沿用旧版默认地址") + ")"
		}
		table := newCLITable(out)
		fmt.Fprintf(table, "%s\t%s\n", cliText(out, "旧版默认地址"), safeCLIText(data["publicUrl"]))
		fmt.Fprintf(table, "%s\t%s\n", cliText(out, "Agent 连接地址"), safeCLIText(agentURL))
		table.Flush()
		renderCLIAdminMessage(out, result)
		return true
	}
	if getString(data, "joinUrl") != "" && (getString(data, "traditionalCommand") != "" || getString(data, "nativeCommand") != "" || getString(data, "windowsCommand") != "" || getString(data, "dockerCommand") != "") {
		renderAgentInvitation(out, data)
		return true
	}
	if raw, ok := data["configs"]; ok {
		configs := objectList(raw)
		w := newCLITable(out)
		fmt.Fprintln(w, cliText(out, "连接名称\tEndpoint\tAccess Key\tSecret Key\t签名版本\t寻址方式"))
		for _, config := range configs {
			credential := func(key string) string {
				if configured, ok := config["credentialsConfigured"].(bool); ok {
					if configured {
						return cliText(out, "已配置")
					}
					return cliText(out, "未配置")
				}
				if value, ok := config[key].(string); ok && value != "" {
					return cliText(out, "已配置")
				}
				return cliText(out, "未配置")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", safeCLIText(config["alias"]), safeCLIText(config["endpoint"]), credential("accessKey"), credential("secretKey"), storageSignatureLabel(out, config), storageAddressingLabel(out, config))
		}
		w.Flush()
		fmt.Fprint(out, cliTextf(out, "共 %d 个存储连接\n", len(configs)))
		renderCLIAdminMessage(out, result)
		return true
	}
	if raw, ok := data["nodes"]; ok {
		nodes := objectList(raw)
		// The local precheck also returns nodes; only registry entries have address.
		if len(nodes) > 0 && getString(nodes[0], "address") == "" {
			return false
		}
		workers, _ := result["workers"].(map[string]interface{})
		w := newCLITable(out)
		fmt.Fprintln(w, cliText(out, "节点\t节点标识\t角色\t连接状态\t扫描"))
		for _, node := range nodes {
			address := getString(node, "address")
			worker, _ := workers[address].(map[string]interface{})
			state := cliText(out, "未读取")
			if worker != nil {
				state = cliText(out, "无法连接")
				if worker["success"] == true {
					state = cliText(out, "在线")
				}
			}
			role := cliText(out, "执行节点")
			if node["agent"] == true {
				role = "Agent"
				state = cliText(out, "离线")
				if node["online"] == true {
					state = cliText(out, "在线")
				}
			}
			if node["master"] == true {
				role = cliText(out, "主节点 / 执行节点")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", safeCLIText(cliNodeLabel(node, address, localeOf(out))), safeCLIText(address), role, state, cliNodeScans(worker))
		}
		w.Flush()
		fmt.Fprint(out, cliTextf(out, "共 %d 个执行节点\n", len(nodes)))
		for _, node := range nodes {
			address := getString(node, "address")
			worker, _ := workers[address].(map[string]interface{})
			if worker["success"] != true {
				if message := getString(worker, "message"); message != "" {
					fmt.Fprintf(out, "%s: %s\n", safeCLIText(cliNodeLabel(node, address, localeOf(out))), safeCLIText(message))
				}
			}
		}
		renderCLIAdminMessage(out, result)
		return true
	}
	if raw, ok := data["rateLimits"]; ok {
		w := newCLITable(out)
		fmt.Fprintln(w, cliText(out, "节点\t类型\t目标上限\t目标来源\t运行上限\t实测速率\t状态"))
		for _, node := range objectList(raw) {
			for _, kind := range []string{"list", "put", "head", "bandwidth", "localOps", "localBandwidth"} {
				rate, _ := node[kind].(map[string]interface{})
				if rate == nil && (kind == "localOps" || kind == "localBandwidth") {
					continue // An Agent before local storage limits has no such row.
				}
				name := map[string]string{"localOps": "local-ops", "localBandwidth": "local-bandwidth"}[kind]
				if name == "" {
					name = kind
				}
				unit, suffix := cliText(out, " 次/秒"), "Qps"
				if kind == "bandwidth" || kind == "localBandwidth" {
					unit, suffix = " Mbps", "Bps"
				}
				format := func(value interface{}, limit bool) string {
					if value == nil {
						return "—"
					}
					number, ok := cliNumeric(value)
					if !ok {
						return "—"
					}
					if limit && number <= 0 {
						return cliText(out, "不限速")
					}
					if kind == "bandwidth" || kind == "localBandwidth" {
						number /= 1e6
					}
					return strconv.FormatFloat(number, 'f', -1, 64) + unit
				}
				target := rate["manualLimit"+suffix]
				if target == nil {
					target = rate["configuredLimit"+suffix]
				}
				state := getString(rate, "state")
				// RAISING: a target raised in service.json is reached in steps,
				// without throttling.
				if translated, ok := map[string]string{"NORMAL": cliText(out, "正常"), "REDUCED": cliText(out, "已降速"), "RECOVERING": cliText(out, "恢复中"), "RECOVERED": cliText(out, "已恢复"), "RAISING": cliText(out, "按新目标逐步提升"), "UNLIMITED": cliText(out, "不限速")}[state]; ok {
					state = translated
				}
				if state == "" {
					state = "—"
				}
				source := cliText(out, "配置目标")
				if rate["limitSource"] == "PERSISTED_MANUAL" {
					source = cliText(out, "已保存目标")
				}
				if target == nil {
					source = "—"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", safeCLIText(cliNodeLabel(node, getString(node, "workerIp"), localeOf(out))), name, format(target, true), source, format(rate["limit"+suffix], true), format(rate["current"+suffix], false), safeCLIText(state))
			}
		}
		w.Flush()
		if len(objectList(raw)) == 0 {
			fmt.Fprintln(out, cliText(out, "暂无返回的节点限速记录"))
		}
		renderCLIAdminMessage(out, result)
		return true
	}
	return false
}

// cliNodeScans is the scans a node runs over its scan concurrency, "1/2",
// or "—" when the node reported no execution status.
func cliNodeScans(worker map[string]interface{}) string {
	status, _ := worker["executionStatus"].(map[string]interface{})
	active, activeKnown := cliNumeric(status["activeScans"])
	capacity, capacityKnown := cliNumeric(status["maxConcurrentScans"])
	if !activeKnown || !capacityKnown || active < 0 || capacity < 1 {
		return "—"
	}
	return fmt.Sprintf("%d/%d", int64(active), int64(capacity))
}

func cliNumeric(value interface{}) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		value, err := number.Float64()
		return value, err == nil
	}
	return 0, false
}

// storageSignatureLabel shows the signature version of a connection; without
// a choice the Master signs with V4.
func storageSignatureLabel(out io.Writer, config map[string]interface{}) string {
	if value, ok := config["useV2SignerType"].(bool); ok {
		if value {
			return "V2"
		}
		return "V4"
	}
	return cliText(out, "默认（V4）")
}

// storageAddressingLabel shows the addressing of a connection, including what
// automatic addressing resolves to.
func storageAddressingLabel(out io.Writer, config map[string]interface{}) string {
	if value, ok := config["pathStyleEnable"].(bool); ok {
		return map[bool]string{true: "Path-style", false: "Virtual-hosted"}[value]
	}
	if value, ok := config["pathStyleEffective"].(bool); ok {
		return cliTextf(out, "自动（%s）", map[bool]string{true: "Path-style", false: "Virtual-hosted"}[value])
	}
	return cliText(out, "自动")
}

// renderStorageCheck prints a connection test or bucket listing.
func renderStorageCheck(out io.Writer, result, data map[string]interface{}, buckets []interface{}) {
	if data["listBucketsDenied"] == true && len(buckets) == 0 {
		// The listing was refused; "0 buckets" would read as an empty account.
		fmt.Fprintln(out, cliText(out, "存储桶：无权列举（ListBuckets 被拒绝）"))
	} else {
		fmt.Fprint(out, cliTextf(out, "存储桶（%d 个）\n", len(buckets)))
	}
	for _, bucket := range buckets {
		fmt.Fprintf(out, "  %s\n", safeCLIText(bucket))
	}
	if pathStyle, ok := data["pathStyle"].(bool); ok {
		label := map[bool]string{true: "Path-style", false: "Virtual-hosted"}[pathStyle]
		if data["pathStyleAuto"] == true {
			label = cliTextf(out, "自动（%s）", label)
		}
		fmt.Fprintf(out, "%s: %s\n", cliText(out, "寻址方式"), label)
	}
	if bucket := getString(data, "checkedBucket"); bucket != "" {
		fmt.Fprint(out, cliTextf(out, "存储桶级检查: 已列举存储桶 %s 中的对象\n", safeCLIText(bucket)))
	} else if bucket := getString(data, "bucketCheckFailed"); bucket != "" {
		fmt.Fprint(out, cliTextf(out, "存储桶级检查: 存储桶 %s 未通过\n", safeCLIText(bucket)))
	}
	// One node runs the check; the others were not checked.
	if node := getString(data, "node"); node != "" {
		fmt.Fprint(out, cliTextf(out, "执行检查的节点: %s\n", safeCLIText(node)))
	}
	if warning := getString(data, "warning"); warning != "" {
		fmt.Fprintf(out, "%s %s\n", cliText(out, "警告:"), safeCLIText(warning))
	}
	if message := getString(result, "message"); message != "" {
		fmt.Fprintln(out, safeCLIText(message))
	}
	if check, ok := result["permissions"].(map[string]interface{}); ok {
		renderPermissionCheck(out, check)
	}
	if note := getString(result, "permissionsNote"); note != "" {
		fmt.Fprintln(out, safeCLIText(note))
	}
}

// Storage requests of a bucket permission check, as the console names them.
// Older Agents abort the multipart upload within the MULTIPART row; newer ones
// report the abort as MULTIPART_ABORT.
var cliPermissionLabels = map[string]string{
	"LIST":            "列举对象（ListObjectsV2）",
	"HEAD":            "读取对象元数据（HeadObject）",
	"GET":             "读取对象内容（GetObject）",
	"PUT":             "写入对象（PutObject，条件写入）",
	"HEAD_WRITTEN":    "读回写入的对象（HeadObject）",
	"MULTIPART":       "分片上传（创建、上传分片）",
	"MULTIPART_ABORT": "中止分片上传（AbortMultipartUpload，用于清理残留分片）",
	"DELETE_PROBE":    "删除测试对象（DeleteObject，迁移不需要）",
}

const cliPermissionMultipartWithAbort = "分片上传（创建、上传分片、中止）"

// cliOptionalPermissions are not needed to write: a migration aborts only an
// upload that already failed, and never deletes.
var cliOptionalPermissions = map[string]bool{"MULTIPART_ABORT": true, "DELETE_PROBE": true}

// cliWritePermissions are the write check's requests.
var cliWritePermissions = map[string]bool{"PUT": true, "HEAD_WRITTEN": true, "MULTIPART": true, "MULTIPART_ABORT": true, "DELETE_PROBE": true}

var cliPermissionSkips = map[string]string{
	"EMPTY_BUCKET":     "存储桶为空，没有可读取的对象",
	"LIST_FAILED":      "列举失败，无法选取要读取的对象",
	"PUT_FAILED":       "写入失败，跳过",
	"NOT_REQUESTED":    "未检查写入，加 --write 检查",
	"NO_SUCH_BUCKET":   "存储桶不存在，不尝试写入",
	"MULTIPART_FAILED": "没有创建分片上传，无需中止",
}

// renderPermissionCheck lists each storage request of a permission check and
// says in one sentence what the bucket can be used for.
func renderPermissionCheck(out io.Writer, check map[string]interface{}) {
	bucket := getString(check, "bucket")
	fmt.Fprintln(out)
	if node := getString(check, "node"); node != "" {
		fmt.Fprint(out, cliTextf(out, "存储桶 %s 的权限检查（由执行节点 %s 检查）：\n", safeCLIText(bucket), safeCLIText(node)))
	} else {
		fmt.Fprint(out, cliTextf(out, "存储桶 %s 的权限检查：\n", safeCLIText(bucket)))
	}
	rows := objectList(check["results"])
	// An older Agent reports no abort row: its multipart row includes it.
	abortReported, multipartRan := false, false
	for _, row := range rows {
		switch getString(row, "operation") {
		case "MULTIPART_ABORT":
			abortReported = true
		case "MULTIPART":
			multipartRan = getString(row, "status") != "SKIPPED"
		}
	}
	abortIncluded := multipartRan && !abortReported
	failed, readFailed, readSkipped, putFailed := 0, 0, false, false
	for _, row := range rows {
		operation, status := getString(row, "operation"), getString(row, "status")
		label := operation
		if key, ok := cliPermissionLabels[operation]; ok {
			label = cliText(out, key)
		}
		if operation == "MULTIPART" && abortIncluded {
			label = cliText(out, cliPermissionMultipartWithAbort)
		}
		write := cliWritePermissions[operation]
		switch status {
		case "PASSED":
			fmt.Fprintf(out, "  [%s] %s\n", cliText(out, "通过"), label)
		case "FAILED":
			fmt.Fprintf(out, "  [%s] %s\n", cliText(out, "未通过"), label)
			message := getString(row, "message")
			if message == "" {
				message = getString(row, "detail")
			}
			fmt.Fprintf(out, "         %s\n", safeCLIText(message))
			if !cliOptionalPermissions[operation] {
				failed++
				if !write {
					readFailed++
				}
				putFailed = putFailed || operation == "PUT"
			}
		default:
			reason := getString(row, "reason")
			if key, ok := cliPermissionSkips[reason]; ok {
				reason = cliText(out, key)
			}
			fmt.Fprintf(out, "  [%s] %s：%s\n", cliText(out, "跳过"), label, safeCLIText(reason))
			if !write {
				readSkipped = true
			}
		}
		if key := getString(row, "key"); key != "" {
			fmt.Fprintf(out, "         %s\n", cliTextf(out, "对象：%s", safeCLIText(key)))
		}
	}
	prefix := getString(check, "prefix")
	switch {
	// Only a failed PUT means the bucket cannot be written where the check
	// wrote; a key limited to another prefix may still write there.
	case failed > 0 && readFailed == 0 && !readSkipped && putFailed && prefix != "":
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 读取正常，但在前缀 %s 下写入失败：可以作为迁移的源，不能作为写入此前缀的目标。\n", safeCLIText(bucket), safeCLIText(prefix)))
	case failed > 0 && readFailed == 0 && !readSkipped && putFailed:
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 读取正常，但在存储桶根目录写入失败：可以作为迁移的源。如果密钥只能写入某个前缀，请加 --prefix 重新检查。\n", safeCLIText(bucket)))
	case failed > 0:
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 有 %d 项检查未通过。\n", safeCLIText(bucket), failed))
	case readSkipped:
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 可以列举对象，但存储桶为空，未能检查读取对象。\n", safeCLIText(bucket)))
	case check["write"] == true && prefix != "":
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 读取正常，也可以在前缀 %s 下写入，可以作为迁移的源或写入此前缀的目标。\n", safeCLIText(bucket), safeCLIText(prefix)))
	case check["write"] == true:
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 读取和写入权限都正常，可以作为迁移的源或目标。\n", safeCLIText(bucket)))
	default:
		fmt.Fprint(out, cliTextf(out, "结论：存储桶 %s 读取权限正常，可以作为迁移的源；作为目标时请加 --write 检查写入。\n", safeCLIText(bucket)))
	}
	if key := getString(check, "leftoverKey"); key != "" {
		fmt.Fprint(out, cliTextf(out, "注意：测试对象 %s 未能删除（删除不是迁移所需的权限），请手动删除。\n", safeCLIText(key)))
	}
	if key := getString(check, "leftoverUploadKey"); key != "" {
		fmt.Fprint(out, cliTextf(out, "注意：分片上传 %s（上传 ID：%s）未能中止，存储桶中留下一个未完成的分片上传，其分片会占用存储并计费。写入不需要中止权限，但缺少它时，迁移中失败的大对象上传也会留下这样的分片。请用有权限的密钥中止此上传，或配置生命周期规则清理未完成的分片上传。\n", safeCLIText(key), safeCLIText(getString(check, "leftoverUploadId"))))
	}
}

func renderCLIAdminMessage(out io.Writer, result map[string]interface{}) {
	seen := map[string]bool{}
	for _, source := range []map[string]interface{}{result, responseData(result)} {
		for _, key := range []string{"message", "warning", "submissionNote"} {
			if message := getString(source, key); message != "" && !seen[message] {
				fmt.Fprintln(out, safeCLIText(message))
				seen[message] = true
			}
		}
	}
}
func renderTaskRows(out io.Writer, tasks []map[string]interface{}, children bool) {
	if len(tasks) == 0 {
		fmt.Fprintln(out, cliText(out, "暂无记录"))
		return
	}
	w := newCLITable(out)
	fmt.Fprintln(w, cliText(out, "ID\t方向\t状态\t来源\t目标\t已迁移/已发现\t进度\t跳过\t失败\t执行节点"))
	for _, task := range tasks {
		id := fmt.Sprintf("#%d", getInt(task, "taskIndex"))
		if children {
			id = "#" + getString(task, "childTaskId")
		}
		status := cliTaskStatusLabel(out, getString(task, "status"))
		if cleanup := taskCleanup(task); cleanup != nil {
			status = taskCleanupLabel(out, cleanup)
		}
		// Until the scan completes, a running scan's own progress moves even
		// while one large directory is read and no object is found yet.
		progress := cliTaskProgress(task)
		if label := cliScanListLabel(out, task); progress == "—" && label != "" {
			progress = label
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s/%s\t%s\t%s\t%s\t%s\n", id, cliDirectionLabel(out, taskDirection(task)), safeCLIText(status), safeCLIText(taskEndpoint(task, true, localeOf(out))), safeCLIText(taskEndpoint(task, false, localeOf(out))), cliTaskCount(task, "putObjectCount"), cliTaskCount(task, "listObjectCount"), progress, cliTaskCount(task, "skippedObjectCount"), cliTaskCount(task, "failedObjectCount"), safeCLIText(taskWorkersDisplay(task, localeOf(out))))
	}
	w.Flush()
	for _, task := range tasks {
		if cleanup := taskCleanup(task); cleanup != nil {
			renderTaskCleanup(out, getInt(task, "taskIndex"), cleanup)
		}
	}
}

// These notices follow every view of a task whose shared directory check was
// skipped, when it was created or when nodes were added: its results are not
// evidence of a complete migration.
const (
	sharedCheckSkippedNotice         = "警告：此任务在创建或加入节点时跳过了共享目录校验，未验证相关执行节点挂载的是同一份存储。若实际不是同一份存储，即使任务显示成功，目标端也可能不完整或不一致。之后加入的节点仍会校验，除非加入时再次确认跳过。"
	sharedCheckSkippedDownloadNotice = "警告：此任务在创建或加入节点时跳过了共享目录校验，未验证相关执行节点挂载的是同一份存储。若实际不是同一份存储，即使任务显示成功，下载的文件也可能分散在各节点各自的目录中，没有一个目录是完整的。之后加入的节点仍会校验，除非加入时再次确认跳过。"
	sharedCheckSkippedReportNotice   = "警告：此报告中的任务在创建或加入节点时跳过了共享目录校验，未验证相关执行节点挂载的是同一份存储。若实际不是同一份存储，即使报告显示成功，目标端也可能不完整或不一致。"
)

func renderTaskDetail(out io.Writer, task map[string]interface{}) {
	if cleanup := taskCleanup(task); cleanup != nil {
		renderTaskCleanup(out, getInt(task, "taskIndex"), cleanup)
	}
	policyCode := getString(task, "conflictPolicy")
	if policyCode == "" {
		policyCode = "SKIP"
		if task["overwrite"] == true {
			policyCode = "OVERWRITE"
		}
	}
	policy := policyCode
	if label := cliConflictLabel(out, policyCode); label != "" {
		policy = label
	}
	distribution := getString(task, "distributionMode")
	if label := cliDistributionLabel(out, distribution, taskDirection(task)); label != "" {
		distribution = label
	}
	bandwidth := cliText(out, "仅受节点上限约束")
	if number, ok := cliNumeric(task["taskBandwidthLimitMbps"]); ok {
		bandwidth = cliNumberText(number) + " Mbps"
	} else if value, ok := task["taskBandwidthLimitMbps"]; ok && value != nil {
		bandwidth = safeCLIText(fmt.Sprint(value)) + " Mbps"
	}
	fields := [][2]string{{cliText(out, "方向"), cliDirectionLabel(out, taskDirection(task))}, {cliText(out, "状态"), cliTaskStatusLabel(out, getString(task, "status"))}, {cliText(out, "来源"), taskEndpoint(task, true, localeOf(out))}, {cliText(out, "目标"), taskEndpoint(task, false, localeOf(out))}, {cliText(out, "执行节点"), taskWorkersDisplay(task, localeOf(out))}, {cliText(out, "冲突策略"), policy}, {cliText(out, "分发方式"), distribution}, {cliText(out, "任务带宽"), bandwidth}, {cliText(out, "已发现"), cliTaskMetric(task, "listObject")}, {cliText(out, "已迁移"), cliTaskTransferred(out, task)}, {cliText(out, "进度"), cliTaskProgress(task)}, {cliText(out, "已跳过"), cliTaskMetric(task, "skippedObject")}, {cliText(out, "失败"), cliTaskMetric(task, "failedObject")}, {cliText(out, "当前速度"), cliTaskCurrentSpeed(out, task)}, {cliText(out, "平均速度"), cliTaskSpeed(task, "averageSpeedBytesPerSecond")}, {cliText(out, "耗时"), getString(task, "duration")}, {cliText(out, "创建时间"), cliTaskTimestamp(task["createTime"])}, {cliText(out, "开始时间"), cliTaskTimestamp(task["startTime"])}, {cliText(out, "结束时间"), cliTaskTimestamp(task["endTime"])}, {cliText(out, "起始 Key"), getString(task, "startKey")}, {cliText(out, "结束 Key"), getString(task, "endKey")}}
	if progress, ok := task["syncState"].(map[string]interface{}); ok {
		fields = append(fields, [2]string{cliText(out, "同步状态"), cliSyncPhase(out, getString(progress, "phase"))}, [2]string{cliText(out, "待处理事件"), fmt.Sprint(getInt(progress, "pending"))}, [2]string{cliText(out, "上次收到事件"), cliTaskTimestamp(progress["lastReceived"])}, [2]string{cliText(out, "上次核对"), cliTaskTimestamp(progress["lastChecked"])}, [2]string{cliText(out, "下次补漏"), cliTaskTimestamp(progress["nextReconcile"])})
		if problem := getString(progress, "lastProblem"); problem != "" {
			fields = append(fields, [2]string{cliText(out, "同步异常"), problem})
		}
	}
	if nodes := cliUnreportedNodes(out, task); nodes != "" {
		// A partial live sample: progress is a lower bound and the speed is
		// unknown until these nodes report again.
		for i, field := range fields {
			if field[0] == cliText(out, "进度") {
				note := [2]string{cliText(out, "实时进度"), cliTextf(out, "执行节点 %s 未上报，已迁移和进度不含其正在传输的部分，速度暂时未知", nodes)}
				fields = append(fields[:i+1], append([][2]string{note}, fields[i+1:]...)...)
				break
			}
		}
	}
	if taskDirection(task) == "OSS_TO_LOCAL" {
		// Parent rows always carry the setting (older tasks report auto); a child
		// row without it inherits the parent's, so do not guess a value there.
		ranged := getString(task, "rangedDownload")
		if ranged == "" && getString(task, "childTaskId") == "" {
			ranged = "auto"
		}
		fields = append(fields, [2]string{cliText(out, "分段下载"), ranged})
	}
	if task["sharedCheckSkipped"] == true {
		fields = append(fields, [2]string{cliText(out, "共享目录校验"), cliText(out, "已跳过（未验证各节点挂载同一份存储）")})
	}
	fields = append(fields, cliTaskRequestRates(out, task)...)
	if limits, ok := task["requestLimits"].(map[string]interface{}); ok {
		fields = append(fields, cliTaskRequestLimitFields(out, limits)...)
	}
	fields = append(fields, cliTaskScopeFields(out, task)...)
	if attention, ok := task["attention"].(map[string]interface{}); ok {
		if message := getString(attention, "message"); message != "" {
			// The Master's one-sentence cause: why objects failed, or that
			// every node of the task is offline.
			fields = append(fields, [2]string{cliText(out, "需要关注"), message})
		}
	}
	for _, key := range []string{"errorCode", "errorMessage"} {
		if value := getString(task, key); value != "" {
			label := cliText(out, "错误代码")
			if key == "errorMessage" {
				label = cliText(out, "失败原因")
				summary := storageErrorSummary(out, value)
				if summary == "" {
					summary = runtimeNoteSummary(out, value)
				}
				if summary != "" {
					fields = append(fields, [2]string{cliText(out, "原因说明"), summary})
				}
			}
			fields = append(fields, [2]string{label, value})
		}
	}
	w := newCLITable(out)
	for _, field := range fields {
		if field[1] != "" {
			fmt.Fprintf(w, "%s\t%s\n", cliText(out, field[0]), safeCLIText(field[1]))
		}
	}
	w.Flush()
	if task["sharedCheckSkipped"] == true {
		notice := sharedCheckSkippedNotice
		if getString(task, "direction") == "OSS_TO_LOCAL" {
			notice = sharedCheckSkippedDownloadNotice
		}
		fmt.Fprintln(out, cliText(out, notice))
	}
	renderScanActivity(out, cliScanActivity(task["scanActivity"]))
	if policyCode == "SKIP" && getInt(task, "skippedObjectCount") > 0 {
		fmt.Fprintln(out, cliText(out, "提示：跳过的对象有两种。目标端已存在的对象只按名称判断，未比较内容，可用 object compare 核对，或用 --conflict changed 重新创建任务以覆盖有变化的对象；扫描后在源端被删除的对象也计为跳过，它们在任务报告（task report）中的原因为 SOURCE_DELETED。"))
	}
	renderTaskMembership(out, task)
}

var fieldLabels = map[string]string{"maxConcurrentChildren": "子任务并发", "objectsPerChild": "每个子任务的对象并发", "maxConcurrentScans": "扫描并发", "requestLimits": "请求上限", "scope": "请求上限范围", "listQps": "LIST / GET QPS", "headQps": "HEAD QPS", "putQps": "PUT QPS", "success": "成功", "message": "说明", "error": "错误", "data": "结果", "nodes": "节点", "workers": "执行节点", "taskIds": "任务 ID", "parentTaskIds": "主任务 ID", "creationIds": "创建记录 ID", "creationId": "创建记录 ID", "submissionStatus": "受理状态", "requestedCount": "请求数量", "requestId": "请求标识", "accepted": "已受理", "ignored": "已忽略", "mode": "重试方式", "retriedChildren": "重试子任务", "retriedObjects": "重试对象", "failed": "失败", "complete": "返回完整", "partial": "部分结果", "unreachableWorkers": "未响应节点", "failedWorkers": "失败节点", "details": "详情", "output": "保存位置", "address": "节点标识", "label": "名称", "executionNodeIp": "执行节点", "workerNode": "执行节点", "workerIp": "执行节点", "recycleNode": "回收节点", "displayName": "节点名称", "displayAddress": "节点 IP", "displayLabel": "节点", "executionNodeName": "节点名称", "executionNodeAddress": "节点 IP", "executionNodeLabel": "执行节点", "workerNodeLabel": "执行节点", "identityOnly": "仅有节点标识", "reachable": "可达", "status": "状态", "limitMbps": "任务带宽 Mbps", "publicUrl": "旧版默认地址", "agentUrl": "Agent 连接地址", "hostname": "主机名", "os": "操作系统", "arch": "架构", "localIps": "网卡 IP", "connectionAddress": "连接来源 IP", "advertisedLocalRoots": "登记目录", "mounts": "挂载目录", "fileSystem": "文件系统", "readOnly": "只读", "lastSeen": "最后连接", "online": "在线", "reasonCode": "原因代码", "retryReasonCode": "重试原因", "freeBytes": "可用空间（字节）", "effectiveUid": "Agent 运行 UID", "writeProbeDirectory": "写入检查目录"}

// cliExceptionReason explains the reason codes of objects whose source
// changed or was deleted after the scan, and of objects of a recovered
// v4.0.x task that the source does not have; other codes stay as they are.
func cliExceptionReason(out io.Writer, value interface{}) string {
	code, _ := value.(string)
	switch code {
	case "SOURCE_CHANGED":
		return cliText(out, "源对象在扫描后已变化，重试会读取其当前版本") + " (" + code + ")"
	case "SOURCE_DELETED":
		return cliText(out, "源对象已在源端删除，已跳过") + " (" + code + ")"
	case "SOURCE_MISSING":
		return cliText(out, "源端找不到旧版（v4.0.x）任务记录的该对象，重试时会重新检查源端") + " (" + code + ")"
	}
	return ""
}

func renderFields(out io.Writer, data map[string]interface{}, indent string) {
	renderFieldsWithNodes(out, data, indent, collectCLINodeDisplays(data))
}

func renderFieldsWithNodes(out io.Writer, data map[string]interface{}, indent string, displays cliNodeDisplays) {
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	// Several fields can name the same thing (workerNode, executionNodeIp);
	// print each label and value once.
	shown := map[string]bool{}
	for _, key := range keys {
		value := data[key]
		// "success" repeats the exit status and the error line.
		if value == nil || key == "success" || key == cliSummaryKey || redundantCLINodeField(key, data) {
			continue
		}
		label := cliText(out, fieldLabels[key])
		if label == "" {
			label = key
		}
		if display, ok := displays[key]; ok {
			label = safeCLIText(cliNodeLabel(display, key, localeOf(out)))
		}
		if cliNodeCollectionField(key) {
			value = cliNodeCollection(value, displays, localeOf(out))
		}
		if key == "executionNodeIp" || key == "workerNode" || key == "workerIp" || key == "recycleNode" {
			if identity, ok := value.(string); ok {
				value = displays.label(identity, localeOf(out))
			}
		}
		if key == "displayLabel" {
			value = cliNodeLabel(data, firstNodeString(data, "address", "id"), localeOf(out))
		}
		switch v := value.(type) {
		case map[string]interface{}:
			fmt.Fprintf(out, "%s%s:\n", indent, label)
			renderFieldsWithNodes(out, v, indent+"  ", displays)
		case []interface{}:
			if len(v) == 0 {
				fmt.Fprintf(out, "%s%s: []\n", indent, label)
				continue
			}
			fmt.Fprintf(out, "%s%s:\n", indent, label)
			for _, item := range v {
				if m, ok := item.(map[string]interface{}); ok {
					fmt.Fprintf(out, "%s  -\n", indent)
					renderFieldsWithNodes(out, m, indent+"    ", displays)
				} else {
					text, _ := cliScalarText(out, key, item)
					fmt.Fprintf(out, "%s  %s\n", indent, safeCLIText(text))
				}
			}
		case []string:
			fmt.Fprintf(out, "%s%s: %s\n", indent, label, safeCLIText(strings.Join(v, ", ")))
		case []int:
			items := make([]string, len(v))
			for i, id := range v {
				items[i] = strconv.Itoa(id)
			}
			fmt.Fprintf(out, "%s%s: %s\n", indent, label, strings.Join(items, ", "))
		default:
			text, show := cliScalarText(out, key, v)
			if key == "reasonCode" || key == "retryReasonCode" {
				if reason := cliExceptionReason(out, v); reason != "" {
					text, show = reason, true
				}
			}
			line := indent + label + ": " + safeCLIText(text)
			if !show || shown[line] {
				continue
			}
			shown[line] = true
			fmt.Fprintln(out, line)
		}
	}
}

func renderIncomplete(out io.Writer, result map[string]interface{}) {
	seen := map[string]bool{}
	displays := collectCLINodeDisplays(result)
	failedLabel, unreachableLabel := cliText(out, "失败节点"), cliText(out, "未响应节点")
	if result[cliOfflineNodesKey] == true {
		// Both lists name the same nodes, printed once.
		failedLabel = cliText(out, "离线且有未完成子任务的节点")
		unreachableLabel = failedLabel
	}
	write := func(context, label string, value interface{}) {
		line := label + ": " + safeCLIText(value)
		if context != "" {
			line = context + " · " + line
		}
		if !seen[line] {
			fmt.Fprintln(out, line)
			seen[line] = true
		}
	}
	for _, notice := range comparisonIncompleteNotice(out, responseData(result)) {
		write("", notice[0], notice[1])
	}
	var visit func(map[string]interface{}, string)
	visit = func(current map[string]interface{}, context string) {
		if id := getInt(current, "taskIndex"); id > 0 {
			context = fmt.Sprintf(cliText(out, "任务 #%d"), id)
		}
		for _, entry := range [][2]string{{"failedWorkers", failedLabel}, {"unreachableWorkers", unreachableLabel}, {"unavailableWorkers", cliText(out, "不可用节点")}, {"truncatedWorkers", cliText(out, "记录被截断的节点")}, {"missingTaskIds", cliText(out, "缺失子任务 ID")}, {"errors", cliText(out, "错误详情")}, {"workerErrors", cliText(out, "节点错误")}, {"nodeErrors", cliText(out, "节点错误")}} {
			if value := current[entry[0]]; nonEmptyCLICollection(value) {
				if cliNodeCollectionField(entry[0]) {
					value = cliNodeCollection(value, displays, localeOf(out))
				}
				write(context, entry[1], value)
			}
		}
		if current["snapshotComplete"] == false {
			write(context, cliText(out, "任务快照"), cliText(out, "不完整"))
		}
		if current["historyComplete"] == false {
			write(context, cliText(out, "调节历史"), cliText(out, "不完整"))
		}
		if message := getString(current, "warning"); message != "" {
			write(context, cliText(out, "提示"), message)
		}
		for _, key := range []string{"data", "task", "child", "localDetails", "subtaskPage"} {
			if nested, ok := current[key].(map[string]interface{}); ok {
				next := context
				if key == "localDetails" {
					next = cliText(out, "本地任务详情")
				}
				visit(nested, next)
			}
		}
		for _, key := range []string{"tasks", "children", "shards", "items", "recycledTasks"} {
			for _, task := range objectList(current[key]) {
				visit(task, context)
			}
		}
		if groups, ok := current["deletedTasks"].(map[string]interface{}); ok {
			keys := make([]string, 0, len(groups))
			for key := range groups {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				for _, task := range objectList(groups[key]) {
					visit(task, context)
				}
			}
		}
	}
	visit(result, "")
}
