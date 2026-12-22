package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func runTaskCommand(client *ApiClient, args []string) (map[string]interface{}, error) {
	if len(args) == 0 {
		return nil, cliErrorf("请指定 task 子命令，使用 task --help 查看")
	}
	action, args := args[0], args[1:]
	switch action {
	case "copy":
		return taskCopy(client, args)
	case "events":
		return taskEvents(client, args)
	case "callback":
		return taskCallback(client, args)
	case "create":
		return runTaskCreate(client, args)
	case "import":
		return runTaskImport(client, args)
	case "import-legacy":
		return runLegacyTaskImport(client, args)
	case "list":
		return taskList(client, args)
	case "show", "children":
		return taskShow(client, args, action == "children")
	case "recover-child":
		return taskRecoverChild(client, args)
	case "progress":
		return taskProgress(client, args)
	case "cleanup-status":
		return taskCleanupStatus(client, args)
	case "stop", "resume", "start", "retry", "delete":
		return taskControl(client, action, args)
	case "trash":
		return taskTrash(client, args)
	case "purge", "restore":
		var flags []string
		if action == "purge" {
			flags = []string{"yes"}
		}
		opts, err := parseCommandOptions(args, nil, flags)
		if err != nil {
			return nil, err
		}
		ids, err := taskIDs(opts.Positionals)
		if err != nil {
			return nil, err
		}
		if action == "restore" {
			return taskControlBatches(client, action, []taskControlGroup{{path: "/restore", ids: ids}}, nil)
		}
		if !opts.Has("yes") {
			return nil, cliErrorf("永久删除指定任务记录不可恢复；确认后添加 --yes")
		}
		return taskControlBatches(client, action, []taskControlGroup{{path: "/permanent-delete", ids: ids}}, nil)
	case "bandwidth":
		return taskBandwidth(client, args)
	case "limits":
		return taskLimits(client, args)
	case "nodes":
		return taskNodes(client, args)
	case "report":
		return taskReport(client, args)
	default:
		return nil, cliErrorf("未知 task 子命令 %q", action)
	}
}

func taskRecoverChild(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := adminOptions(args, nil, nil, 1)
	if err != nil {
		return nil, err
	}
	childID := strings.TrimPrefix(opts.Positionals[0], "#")
	parent, number, ok := strings.Cut(childID, "-")
	parentID, parentErr := taskID(parent)
	childNumber, childErr := taskID(number)
	if !ok || !regexp.MustCompile(`^[1-9][0-9]*-[1-9][0-9]*$`).MatchString(childID) || parentErr != nil || childErr != nil {
		return nil, cliErrorf("子任务编号应为 主任务ID-序号，序号从 1 开始")
	}
	return client.Post(fmt.Sprintf("/tasks/%d/children/%d/recover", parentID, childNumber), map[string]interface{}{})
}

func taskTrash(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := adminOptions(args, []string{"task-id", "worker", "direction", "search", "before-id", "limit"}, nil, 0)
	if err != nil {
		return nil, err
	}
	var selectedID int
	if opts.Has("task-id") {
		selectedID, err = taskID(opts.Value("task-id"))
		if err != nil {
			return nil, err
		}
	}
	if opts.Has("worker") {
		if err := adminNodeAddress(opts.Value("worker")); err != nil {
			return nil, err
		}
	}
	direction := strings.ToUpper(strings.ReplaceAll(opts.Value("direction"), "-", "_"))
	if direction != "" && direction != "URL_TO_OSS" && direction != "OSS_TO_OSS" && direction != "OSS_TO_LOCAL" && direction != "LOCAL_TO_OSS" {
		return nil, cliErrorf("无效迁移方向 %q", opts.Value("direction"))
	}
	query := url.Values{}
	if err := taskPageQuery(opts, query); err != nil {
		return nil, err
	}
	endpoint := "/deleted-tasks"
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	result, err := client.Get(endpoint)
	if err != nil {
		return result, err
	}
	data := responseData(result)
	groups, ok := data["deletedTasks"].(map[string]interface{})
	if !ok {
		return result, cliErrorf("服务未返回有效的回收站任务列表")
	}
	rows := []map[string]interface{}{}
	invalidWorkers := []string{}
	displays := collectCLINodeDisplays(result)
	for worker, raw := range groups {
		workerRows, valid := cliObjectRows(raw)
		if !valid {
			invalidWorkers = append(invalidWorkers, worker)
		}
		for _, original := range workerRows {
			row := withCLINodeDisplay(original, worker, displays)
			row["recycleNode"] = worker
			if getString(row, "workerNode") == "" {
				row["workerNode"] = worker
			}
			if selectedID > 0 && getInt(row, "taskIndex") != selectedID || direction != "" && taskDirection(row) != direction {
				continue
			}
			if opts.Has("worker") && worker != opts.Value("worker") && !cliTaskHasWorker(row, opts.Value("worker")) {
				continue
			}
			if query := strings.ToLower(opts.Value("search")); query != "" && !strings.Contains(strings.ToLower(fmt.Sprint(row["taskIndex"], " ", taskEndpoint(row, true), " ", taskEndpoint(row, false), " ", taskWorkers(row), " ", taskWorkersDisplay(row, client.locale))), query) {
				continue
			}
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if getInt(rows[i], "taskIndex") != getInt(rows[j], "taskIndex") {
			return getInt(rows[i], "taskIndex") > getInt(rows[j], "taskIndex")
		}
		return getString(rows[i], "recycleNode") < getString(rows[j], "recycleNode")
	})
	// Keep the original envelope and node groups for JSON consumers and partial-result diagnostics.
	data["recycledTasks"], data["filteredCount"] = rows, len(rows)
	if len(invalidWorkers) > 0 {
		sort.Strings(invalidWorkers)
		data["invalidWorkers"], data["partial"], data["complete"] = invalidWorkers, true, false
		data["warning"] = client.text("部分节点未返回有效的回收站记录")
	}
	return result, nil
}

func cliTaskHasWorker(task map[string]interface{}, worker string) bool {
	for _, address := range strings.Split(taskWorkers(task), ",") {
		if strings.TrimSpace(address) == worker {
			return true
		}
	}
	return false
}
func taskList(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := parseCommandOptions(args, []string{"status", "source", "dest", "worker", "direction", "search", "before-id", "limit"}, []string{"all", "a", "compact"})
	if err != nil {
		return nil, err
	}
	if len(opts.Positionals) > 0 {
		return nil, cliErrorf("task list 不接受位置参数")
	}
	query := url.Values{}
	query.Set("includeSubtasks", "false")
	if err := taskPageQuery(opts, query); err != nil {
		return nil, err
	}
	for flag, param := range map[string]string{"source": "sourceBucket", "dest": "destBucket", "worker": "workerNode"} {
		if opts.Has(flag) {
			query.Set(param, opts.Value(flag))
		}
	}
	if opts.Has("status") {
		status := strings.ToUpper(opts.Value("status"))
		switch status {
		case "PENDING", "WAITING", "RUNNING", "LIST_DONE", "RECOVERABLE", "RESUMING", "STOPPING", "STOPPED", "COMPLETED", "PARTIAL_FAILED", "FAILED":
		default:
			return nil, cliErrorf("无效任务状态 %q", status)
		}
		query.Set("status", status)
	}
	direction := strings.ToUpper(strings.ReplaceAll(opts.Value("direction"), "-", "_"))
	if direction != "" && direction != "URL_TO_OSS" && direction != "OSS_TO_OSS" && direction != "OSS_TO_LOCAL" && direction != "LOCAL_TO_OSS" {
		return nil, cliErrorf("无效迁移方向 %q", opts.Value("direction"))
	}
	result, err := taskListPages(client, query, opts.Has("all") || opts.Has("a"))
	// A later page may fail after valid rows have arrived. Keep the error,
	// but apply the same local filters to those rows as to a complete list.
	if err != nil && getInt(responseData(result), "pages") == 0 {
		return result, err
	}
	filtered := []map[string]interface{}{}
	for _, task := range objectList(responseData(result)["tasks"]) {
		if direction != "" && taskDirection(task) != direction {
			continue
		}
		if q := strings.ToLower(opts.Value("search")); q != "" && !strings.Contains(strings.ToLower(fmt.Sprint(task["taskIndex"], " ", taskEndpoint(task, true), " ", taskEndpoint(task, false), " ", taskWorkers(task), " ", taskWorkersDisplay(task, client.locale))), q) {
			continue
		}
		filtered = append(filtered, task)
	}
	sort.SliceStable(filtered, func(i, j int) bool { return getInt(filtered[i], "taskIndex") > getInt(filtered[j], "taskIndex") })
	responseData(result)["tasks"] = filtered
	responseData(result)["filteredCount"] = len(filtered)
	if opts.Has("compact") && !client.machineOutput {
		result[cliCompactListKey] = true
	}
	return result, err
}

func taskPageQuery(opts commandOptions, query url.Values) error {
	for _, flag := range []string{"before-id", "limit"} {
		if !opts.Has(flag) {
			continue
		}
		if len(opts.Values[flag]) != 1 {
			return cliErrorf("--%s 只能指定一次", flag)
		}
		value, err := strconv.ParseInt(opts.Value(flag), 10, 64)
		if err != nil || value <= 0 || flag == "limit" && value > 10000 {
			return cliErrorf("--%s 必须为正整数；--limit 不得超过 10000", flag)
		}
		name := flag
		if flag == "before-id" {
			name = "beforeId"
		}
		query.Set(name, strconv.FormatInt(value, 10))
	}
	return nil
}
func taskDirection(task map[string]interface{}) string {
	if direction := getString(task, "direction"); direction != "" {
		return direction
	}
	return "OSS_TO_OSS"
}
func localTask(task map[string]interface{}) bool {
	direction := taskDirection(task)
	return direction == "OSS_TO_LOCAL" || direction == "LOCAL_TO_OSS"
}

// Child rows carry the actual execution node as well as their parent's member
// list. Select the actual node before consulting the aggregate membership.
func taskWorkerNode(task map[string]interface{}) string {
	for _, key := range []string{"executionNodeIp", "workerNode"} {
		if value := getString(task, key); value != "" {
			return value
		}
	}
	return ""
}
func taskIsChild(task map[string]interface{}) bool {
	return getString(task, "childTaskId") != "" || getString(task, "shardId") != "" || (getInt(task, "parentTaskId") > 0 && getInt(task, "parentTaskId") != getInt(task, "taskIndex"))
}
func taskBindings(task, endpoint map[string]interface{}) []map[string]interface{} {
	if bindings := objectList(endpoint["nodeBindings"]); len(bindings) > 0 {
		return bindings
	}
	return objectList(task["nodeBindings"])
}
func taskWorkers(task map[string]interface{}) string {
	if taskIsChild(task) {
		if node := taskWorkerNode(task); node != "" {
			return node
		}
	}
	for _, key := range []string{"participatingWorkerNodes", "eligibleWorkerNodes"} {
		nodes := []string{}
		seen := map[string]bool{}
		add := func(node string) {
			if node != "" && !seen[node] {
				seen[node] = true
				nodes = append(nodes, node)
			}
		}
		switch values := task[key].(type) {
		case []interface{}:
			for _, value := range values {
				if node, ok := value.(string); ok {
					add(node)
				}
			}
		case []string:
			for _, node := range values {
				add(node)
			}
		}
		if len(nodes) > 0 {
			return strings.Join(nodes, ",")
		}
	}
	nodes := []string{}
	seen := map[string]bool{}
	for _, key := range []string{"sourceEndpoint", "destinationEndpoint"} {
		endpoint, _ := task[key].(map[string]interface{})
		for _, binding := range taskBindings(task, endpoint) {
			if node := getString(binding, "executionNodeIp"); node != "" && !seen[node] {
				seen[node] = true
				nodes = append(nodes, node)
			}
		}
	}
	if len(nodes) > 0 {
		return strings.Join(nodes, ",")
	}
	if node := taskWorkerNode(task); node != "" {
		return node
	}
	return "—"
}
func taskEndpoint(task map[string]interface{}, source bool, locales ...cliLocale) string {
	endpointKey, bucketKey, aliasKey := "destinationEndpoint", "destBucket", "destS3Alias"
	if source {
		endpointKey, bucketKey, aliasKey = "sourceEndpoint", "sourceBucket", "sourceS3Alias"
	}
	endpoint, _ := task[endpointKey].(map[string]interface{})
	if endpoint["type"] == "URL" || source && taskDirection(task) == "URL_TO_OSS" {
		if count := getInt(endpoint, "urlCount"); count > 0 {
			return fmt.Sprintf("URL × %d", count)
		}
		return "URL"
	}

	isLocal := endpoint["type"] == "LOCAL" || (source && taskDirection(task) == "LOCAL_TO_OSS") || (!source && taskDirection(task) == "OSS_TO_LOCAL")
	if isLocal {
		bindings := taskBindings(task, endpoint)
		if taskIsChild(task) {
			if path := getString(task, "localPath"); path != "" {
				return path
			}
			node := taskWorkerNode(task)
			for _, binding := range bindings {
				if node != "" && getString(binding, "executionNodeIp") == node {
					if path := getString(binding, "localPath"); path != "" {
						return path
					}
				}
			}
		}
		paths := []string{}
		seen := map[string]bool{}
		displays := collectCLINodeDisplays(task)
		language := localeZH
		if len(locales) > 0 {
			language = locales[0]
		}
		for _, binding := range bindings {
			path := getString(binding, "localPath")
			if path == "" {
				continue
			}
			if node := getString(binding, "executionNodeIp"); node != "" {
				path = displays.label(node, language) + ":" + path
			}
			if !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
		}
		if len(paths) > 0 {
			return strings.Join(paths, ", ")
		}
		for _, key := range []string{"localPath", "path"} {
			if path := getString(endpoint, key); path != "" {
				return path
			}
		}
		if path := getString(task, "localPath"); path != "" {
			return path
		}
		return language.text("本地文件系统")
	}
	bucket := getString(task, bucketKey)
	alias := getString(task, aliasKey)
	if bucket == "" {
		bucket = getString(endpoint, "bucket")
	}
	if alias == "" {
		alias = getString(endpoint, "s3Alias")
	}
	if bucket != "" {
		if alias != "" && !strings.Contains(bucket, "/") {
			return alias + "/" + bucket
		}
		return bucket
	}
	return "—"
}
func taskByID(client *ApiClient, id int) (map[string]interface{}, map[string]interface{}, error) {
	result, err := client.Get(fmt.Sprintf("/tasks/%d", id))
	if err != nil {
		return result, nil, err
	}
	row := responseData(result)
	if getInt(row, "taskIndex") != id {
		return result, nil, cliErrorf("服务未返回请求的主任务 #%d", id)
	}
	return result, row, nil
}
func taskShow(client *ApiClient, args []string, childrenOnly bool) (map[string]interface{}, error) {
	opts, err := adminOptions(args, []string{"child", "node", "offset", "limit", "cursor", "order"}, []string{"active"}, 1)
	if err != nil {
		return nil, err
	}
	id, err := taskID(opts.Positionals[0])
	if err != nil {
		return nil, err
	}
	limit, err := adminInteger(opts, "limit", 25, 1, 200)
	if err != nil {
		return nil, err
	}
	offset, err := adminInteger(opts, "offset", 0, 0, math.MaxInt32-limit)
	if err != nil {
		return nil, err
	}
	if opts.Has("node") {
		if !opts.Has("child") {
			return nil, cliErrorf("--node 仅用于选择 --child 对应节点")
		}
		if err := adminNodeAddress(opts.Value("node")); err != nil {
			return nil, err
		}
	}
	var childNumber int
	if opts.Has("child") {
		if childrenOnly || opts.Has("offset") || opts.Has("limit") || opts.Has("active") || opts.Has("cursor") || opts.Has("order") {
			return nil, cliErrorf("--child 仅用于 task show，且不能与分页选项同时使用")
		}
		parentText, childText, hasNumber := strings.Cut(strings.TrimPrefix(opts.Value("child"), "#"), "-")
		parentID, parentErr := taskID(parentText)
		childNumber, err = taskID(childText)
		if !hasNumber || parentErr != nil || err != nil || parentID != id {
			return nil, cliErrorf("子任务编号应为 %d-序号，序号从 1 开始", id)
		}
	}
	query := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
	if opts.Has("active") {
		query.Set("view", "active")
	}
	order := opts.Value("order")
	if order == "" {
		order = "priority"
		if opts.Has("offset") && !opts.Has("cursor") {
			order = "id"
		}
	}
	if order != "priority" && order != "id" {
		return nil, cliErrorf("--order 必须为 priority 或 id")
	}
	if order == "priority" {
		query.Set("order", order)
	}
	if opts.Has("cursor") {
		if order != "priority" || strings.TrimSpace(opts.Value("cursor")) == "" {
			return nil, cliErrorf("--cursor 必须为非空游标，且需要按 priority 排序")
		}
		query.Set("cursor", opts.Value("cursor"))
	}
	snapshot, task, err := taskByID(client, id)
	if err != nil {
		return snapshot, err
	}
	path := fmt.Sprintf("/tasks/%d/children?%s", id, query.Encode())
	if childNumber > 0 {
		path = fmt.Sprintf("/tasks/%d/children/%d", id, childNumber)
		if opts.Has("node") {
			path += "?executionNodeIp=" + url.QueryEscape(opts.Value("node"))
		}
	}
	page, err := client.Get(path)
	result := map[string]interface{}{"task": task, "partial": incompleteResult(snapshot) || incompleteResult(task) || incompleteResult(page), "unreachableWorkers": snapshot["unreachableWorkers"]}
	if err != nil {
		result["subtaskPage"] = page
		return result, err
	}
	data := responseData(page)
	children, valid := cliObjectRows(data["items"])
	if !valid {
		result["partial"] = true
		return result, cliErrorf("服务未返回有效的子任务列表")
	}
	result["children"] = children
	if childNumber == 0 {
		data["order"] = order
		data["view"] = "all"
		if opts.Has("active") {
			data["view"] = "active"
		}
	}
	result["subtaskPage"] = data
	for _, key := range []string{"snapshotComplete", "missingTaskIds"} {
		if value, ok := task[key]; ok {
			result[key] = value
		}
	}
	for _, key := range []string{"unavailableWorkers", "failedWorkers", "nodeErrors"} {
		if value, ok := responseData(snapshot)[key]; ok {
			result[key] = value
		}
	}
	if opts.Has("child") {
		matches := []map[string]interface{}{}
		for _, child := range children {
			if getString(child, "childTaskId") == fmt.Sprintf("%d-%d", id, childNumber) && (!opts.Has("node") || taskWorkerNode(child) == opts.Value("node")) {
				matches = append(matches, child)
			}
		}
		if len(matches) != 1 {
			return result, cliErrorf("子任务 %q 匹配到 %d 条记录；检查编号，必要时指定 --node", opts.Value("child"), len(matches))
		}
		result["child"] = matches[0]
		delete(result, "children")
	}
	if childrenOnly {
		delete(result, "task")
		result["parentTaskId"] = id
	}
	return result, nil
}

func cliObjectRows(value interface{}) ([]map[string]interface{}, bool) {
	rows := objectList(value)
	switch raw := value.(type) {
	case []interface{}:
		return rows, len(rows) == len(raw)
	case []map[string]interface{}:
		for _, row := range raw {
			if row == nil {
				return rows, false
			}
		}
		return rows, true
	default:
		return rows, false
	}
}

var legacyChildIndex = regexp.MustCompile(`(?:-oss-|-local-|batch-|^oss-.+-)([0-9]+)$`)
var naturalParts = regexp.MustCompile(`[0-9]+|[^0-9]+`)

func naturalLess(a, b string) bool {
	aa, bb := naturalParts.FindAllString(a, -1), naturalParts.FindAllString(b, -1)
	for i := 0; i < len(aa) && i < len(bb); i++ {
		if aa[i] == bb[i] {
			continue
		}
		an, ae := strconv.Atoi(aa[i])
		bn, be := strconv.Atoi(bb[i])
		if ae == nil && be == nil && an != bn {
			return an < bn
		}
		return aa[i] < bb[i]
	}
	return len(aa) < len(bb)
}
func numberCLIChildren(parent int, children []map[string]interface{}, childIDs interface{}) []map[string]interface{} {
	indices := map[int]int{}
	if ids, ok := childIDs.([]interface{}); ok {
		for i, id := range ids {
			indices[getInt(map[string]interface{}{"id": id}, "id")] = i
		}
	}
	indexOf := func(task map[string]interface{}) int {
		if v, ok := task["shardIndex"]; ok && v != nil {
			var n int64
			valid := true
			switch value := v.(type) {
			case int:
				n = int64(value)
			case int64:
				n = value
			case float64:
				n = int64(value)
				valid = value == float64(n)
			case json.Number:
				var err error
				n, err = value.Int64()
				valid = err == nil
			default:
				valid = false
			}
			if valid && n >= 0 && n < math.MaxInt32 {
				return int(n)
			}
		}
		if m := legacyChildIndex.FindStringSubmatch(getString(task, "shardId")); m != nil {
			if i, err := strconv.Atoi(m[1]); err == nil && i < math.MaxInt32 {
				return i
			}
		}
		if i, ok := indices[getInt(task, "taskIndex")]; ok {
			return i
		}
		return math.MaxInt32
	}
	result := []map[string]interface{}{}
	for _, child := range children {
		if getInt(child, "taskIndex") == parent && getString(child, "shardId") == "discovery" {
			continue
		}
		copy := map[string]interface{}{}
		for k, v := range child {
			copy[k] = v
		}
		result = append(result, copy)
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := indexOf(result[i]), indexOf(result[j])
		if a != b {
			return a < b
		}
		key := func(t map[string]interface{}) string {
			if v := getString(t, "shardId"); v != "" {
				return v
			}
			return fmt.Sprint(t["taskIndex"])
		}
		return naturalLess(key(result[i]), key(result[j]))
	})
	occupied := map[int]bool{}
	for _, task := range result {
		if i := indexOf(task); i != math.MaxInt32 {
			occupied[i+1] = true
		}
	}
	next := 1
	for _, task := range result {
		index := indexOf(task)
		var n int
		if index == math.MaxInt32 {
			for occupied[next] {
				next++
			}
			n = next
			occupied[n] = true
			next++
		} else {
			n = index + 1
		}
		task["childTaskId"] = fmt.Sprintf("%d-%d", parent, n)
	}
	return result
}

var legacyStartFailure = regexp.MustCompile(`失败[:：]\s*[1-9][0-9]*`)

func taskBandwidth(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := parseCommandOptions(args, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(opts.Positionals) < 1 || len(opts.Positionals) > 2 {
		return nil, cliErrorf("用法: task bandwidth <ID> [Mbps|unlimited]")
	}
	id, err := taskID(opts.Positionals[0])
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/tasks/%d/bandwidth-limit", id)
	if len(opts.Positionals) == 1 {
		return client.Get(path)
	}
	var value interface{}
	if opts.Positionals[1] != "unlimited" {
		n, err := strconv.ParseFloat(opts.Positionals[1], 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0.1 || n > 1000000 {
			return nil, cliErrorf("任务带宽为 0.1–1000000 Mbps；取消额外限制使用 unlimited")
		}
		value = n
	}
	return client.Put(path, map[string]interface{}{"limitMbps": value})
}
func taskReport(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := parseCommandOptions(args, []string{"output"}, nil)
	if err != nil {
		return nil, err
	}
	if len(opts.Positionals) != 1 {
		return nil, cliErrorf("用法: task report <ID> [--output 文件.zip]")
	}
	id, err := taskID(opts.Positionals[0])
	if err != nil {
		return nil, err
	}
	output := opts.Value("output")
	if output == "" {
		output = fmt.Sprintf("task-%d-report.zip", id)
	}
	if output == "-" {
		return taskReportToStdout(client, id)
	}
	if err := client.Download("GET", fmt.Sprintf("/task-reports/%d", id), nil, output); err != nil {
		return nil, err
	}
	result := map[string]interface{}{"success": true, "taskId": id, "output": output, "message": client.text("任务报告已保存")}
	if err := taskReportCompleteness(output, result); err != nil {
		return result, err
	}
	if getString(result, "reportKind") == "" {
		// An older Master: no completeness information to show.
		setCLISummary(result, client.locale.format("任务 #%d 的报告已保存到 %s", id, output))
	}
	return result, nil
}

// taskReportToStdout writes the verified report to standard output. The
// report is downloaded and checked completely first, so a failed download
// never leaves part of a ZIP on standard output.
//
// An incomplete report is still written, then reported on standard error
// with exit status 3, as for a report saved to a file.
func taskReportToStdout(client *ApiClient, id int) (map[string]interface{}, error) {
	if client.machineOutput {
		return nil, cliUsageErrorf("--output - 把报告写到标准输出，不能与 --json 同时使用")
	}
	directory, err := os.MkdirTemp("", "oss-transfer-report-")
	if err != nil {
		return nil, cliErrorf("创建报告临时文件失败: %w", err)
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "report.zip")
	if err := client.Download("GET", fmt.Sprintf("/task-reports/%d", id), nil, path); err != nil {
		return nil, err
	}
	result := map[string]interface{}{"success": true, "taskId": id, "output": "-"}
	if err := taskReportCompleteness(path, result); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, cliErrorf("保存报告失败: %w", err)
	}
	defer file.Close()
	output := client.output
	if output == nil {
		output = os.Stdout
	}
	if _, err := io.Copy(output, file); err != nil {
		return nil, cliErrorf("写入标准输出失败: %w", err)
	}
	if result["complete"] != false {
		return nil, nil
	}
	// Standard output holds the ZIP: print nothing else there.
	quietCLIResult(result)
	reasons := cliStringList(result["incompleteReasons"])
	labels := make([]string, len(reasons))
	writer := &cliLocaleWriter{locale: client.locale}
	for i, reason := range reasons {
		labels[i] = taskReportReason(writer, reason, cliStringList(result["unreachableNodes"]))
	}
	return result, cliErrorf("任务报告已写到标准输出，但报告不完整：%s", strings.Join(labels, "; "))
}
