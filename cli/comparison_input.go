package main

import (
	"strconv"
	"strings"
)

// Only path filters repeat. Parse them before opening a local manifest or
// contacting the Master so invalid options cannot start a partial comparison.
func comparisonInput(args []string) (map[string]interface{}, error) {
	values := []string{
		"task-id", "node", "source-bucket", "dest-bucket", "source-local", "dest-local", "url-list",
		"source-prefix", "dest-prefix", "source-key", "dest-key", "scope", "mode", "checkers", "date-after", "date-before",
	}
	for _, f := range filterFlags {
		values = append(values, f.flag)
	}
	o, err := parseCommandOptions(args, values, []string{"size-only", "one-way", "download"})
	if err != nil {
		return nil, err
	}
	if len(o.Positionals) != 0 {
		return nil, cliErrorf("需要 %d 个位置参数，实际收到 %d 个", 0, len(o.Positionals))
	}
	for flag, items := range o.Values {
		if len(items) > 1 && !isFilterFlag(flag) {
			return nil, cliErrorf("--%s 只能指定一次", flag)
		}
		if o.Has("task-id") && flag != "task-id" && flag != "node" && flag != "mode" && flag != "checkers" {
			return nil, cliErrorf("--task-id 不能覆盖端点、范围或筛选条件")
		}
	}
	mode := o.Value("mode")
	if o.Has("size-only") && o.Has("download") || o.Has("mode") && (o.Has("size-only") || o.Has("download")) {
		return nil, cliErrorf("--mode、--size-only 和 --download 只能选一个")
	}
	local := o.Has("source-local") || o.Has("dest-local")
	switch {
	case o.Has("download"):
		mode = "content"
	case o.Has("size-only") || mode == "size":
		mode = "size-only"
	case !o.Has("mode") && (local || o.Has("url-list")):
		mode = "size-only"
	case !o.Has("mode"):
		mode = "metadata"
	}
	if mode != "content" && mode != "metadata" && mode != "size-only" {
		return nil, cliErrorf("比对方式须为 metadata、size-only 或 content")
	}
	if mode == "metadata" && (local || o.Has("url-list")) {
		return nil, cliErrorf("元数据比对需要两个存储桶")
	}
	row := map[string]interface{}{"mode": mode}
	if o.Has("checkers") {
		n, err := strconv.Atoi(o.Value("checkers"))
		if err != nil || n < 1 || n > 64 {
			return nil, cliErrorf("--checkers 须为 1 至 64 的整数")
		}
		row["checkers"] = n
	}
	if o.Has("one-way") {
		row["oneWay"] = true
	}
	if local && !o.Has("node") {
		return nil, cliErrorf("比对本地目录需要 --node")
	}
	if o.Has("node") {
		if err := adminNodeAddress(o.Value("node")); err != nil {
			return nil, err
		}
		row["node"] = o.Value("node")
	}
	if o.Has("task-id") {
		id, err := taskID(o.Value("task-id"))
		if err != nil {
			return nil, err
		}
		row["taskId"] = id
		return row, nil
	}
	scope := o.Value("scope")
	if scope == "" {
		scope = "prefix"
		if o.Has("source-key") || o.Has("dest-key") {
			scope = "object"
		}
	}
	if scope != "prefix" && scope != "object" || scope == "prefix" && (o.Has("source-key") || o.Has("dest-key")) || scope == "object" && (o.Has("source-prefix") || o.Has("dest-prefix")) {
		return nil, cliErrorf("范围比对使用 --source-prefix/--dest-prefix，单对象使用 --source-key/--dest-key")
	}
	source, dest := o.Value("source-prefix"), o.Value("dest-prefix")
	if scope == "object" {
		source, dest = o.Value("source-key"), o.Value("dest-key")
		if source == "" || dest == "" {
			return nil, cliErrorf("单对象比对须同时指定源和目标 Key")
		}
	}
	row["sourcePrefix"], row["destPrefix"], row["scope"] = source, dest, scope
	for _, side := range []string{"source", "dest"} {
		bucket, dir := side+"-bucket", side+"-local"
		endpoint := "sourceEndpoint"
		if side == "dest" {
			endpoint = "destinationEndpoint"
		}
		if side == "source" && o.Has("url-list") {
			if o.Has(dir) || o.Has(bucket) {
				return nil, cliErrorf("每端只能选择一种存储类型")
			}
			continue
		}
		if o.Has(dir) {
			if o.Has(bucket) {
				return nil, cliErrorf("每端只能选择一种存储类型")
			}
			if !agentAbsolutePath(o.Value(dir)) {
				return nil, cliErrorf("--%s 需要执行节点上的绝对路径", dir)
			}
			row[endpoint] = map[string]interface{}{"type": "LOCAL", "localPath": o.Value(dir)}
			continue
		}
		parts := strings.Split(o.Value(bucket), "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, cliErrorf("--%s 必须使用 连接名称/Bucket 格式", bucket)
		}
		row[side+"Bucket"] = o.Value(bucket)
	}
	if err := addObjectFilters(row, o); err != nil {
		return nil, err
	}
	for flag, field := range map[string]string{"date-after": "dateAfter", "date-before": "dateBefore"} {
		if o.Has(flag) {
			if o.Value(flag) == "" {
				return nil, cliErrorf("--%s 不能为空", flag)
			}
			row[field] = o.Value(flag)
		}
	}
	if o.Has("url-list") {
		items, err := readURLList(o.Value("url-list"))
		if err != nil {
			return nil, err
		}
		row["sourceEndpoint"] = map[string]interface{}{"type": "URL", "urls": items}
	}
	return row, nil
}
