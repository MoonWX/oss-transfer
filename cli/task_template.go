package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

func taskCopy(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := adminOptions(args, []string{"output"}, nil, 1)
	if err != nil {
		return nil, err
	}
	id, err := taskID(opts.Positionals[0])
	if err != nil {
		return nil, err
	}
	path := opts.Value("output")
	if path == "" {
		path = fmt.Sprintf("task-%d.json", id)
	}
	if path == "-" {
		return nil, cliErrorf("请指定导出文件")
	}
	result, err := client.Get(fmt.Sprintf("/tasks/%d/template", id))
	if err != nil {
		return result, err
	}
	data := responseData(result)
	kind, _ := data["kind"].(string)
	row, _ := data["request"].(map[string]interface{})
	if row == nil || (kind != "buckets" && kind != "tasks" && kind != "local") {
		return nil, cliErrorf("服务未返回任务配置")
	}
	if err := createValidateRow(row, kind); err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent([]map[string]interface{}{row}, "", "  ")
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, cliErrorf("无法创建导出文件（不会覆盖已有文件）: %w", err)
	}
	_, err = file.Write(append(raw, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	response := map[string]interface{}{"success": true, "output": path, "kind": kind, "taskId": id}
	setCLISummary(response, client.locale.format("已复制任务配置到 %s，导入类型为 %s", path, kind))
	return response, nil
}

// task events reads a single provider envelope. A queue bridge must only
// acknowledge its upstream message after the command reports success.
func taskEvents(client *ApiClient, args []string) (map[string]interface{}, error) {
	opts, err := adminOptions(args, []string{"file", "provider"}, nil, 1)
	if err != nil {
		return nil, err
	}
	id, err := taskID(opts.Positionals[0])
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("/tasks/%d/events", id)
	if opts.Has("provider") {
		provider := opts.Value("provider")
		if callbackAuth(provider) == "" {
			return nil, cliErrorf("不支持该事件来源")
		}
		endpoint += "?provider=" + provider
	}
	var input io.Reader = os.Stdin
	if path := opts.Value("file"); path != "" && path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, (2<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 2<<20 || !json.Valid(data) {
		return nil, cliErrorf("事件须为单个 JSON，最大 2 MiB")
	}
	result, err := client.Post(endpoint, json.RawMessage(data))
	if err != nil {
		return result, err
	}
	receipt := responseData(result)
	if result["success"] != true || receipt["accepted"] == nil || receipt["pending"] == nil {
		return nil, cliErrorf("服务未确认接收事件")
	}
	setCLISummary(result, client.locale.format("已接收 %d，合并 %d，忽略 %d，待处理 %d", getInt(receipt, "accepted"), getInt(receipt, "coalesced"), getInt(receipt, "ignored"), getInt(receipt, "pending")))
	return result, nil
}
