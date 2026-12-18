package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

func agentShow(client *ApiClient, args []string) (map[string]interface{}, error) {
	o, err := adminOptions(args, nil, nil, 1)
	if err != nil {
		return nil, err
	}
	address := o.Positionals[0]
	if err := adminNodeAddress(address); err != nil {
		return nil, err
	}
	result, err := runNodeAdmin(client, "list", nil)
	if err != nil {
		return result, err
	}
	var selected map[string]interface{}
	for _, raw := range adminArray(adminData(result)["nodes"]) {
		node, _ := raw.(map[string]interface{})
		if node["address"] == address {
			selected = node
			break
		}
	}
	if selected == nil {
		return nil, cliErrorf("节点未注册: %s", address)
	}
	workers, _ := result["workers"].(map[string]interface{})
	worker, _ := workers[address].(map[string]interface{})
	complete := worker["success"] == true
	result = map[string]interface{}{"success": true, "node": selected, "status": worker, "complete": complete, "partial": !complete}
	if !complete {
		result["failedWorkers"] = []string{address}
	}
	return result, nil
}

func agentUpdate(client *ApiClient, args []string) (map[string]interface{}, error) {
	o, err := parseCommandOptions(args, []string{"label", "local-root", "child-concurrency", "object-concurrency", "scan-concurrency", "finalize-concurrency", "concurrency-mode"}, []string{"clear-local-roots"})
	if err != nil {
		return nil, err
	}
	if len(o.Positionals) != 1 || len(o.Values["label"]) > 1 || !o.Has("label") && !o.Has("local-root") && !o.Has("clear-local-roots") && !o.Has("child-concurrency") && !o.Has("object-concurrency") && !o.Has("scan-concurrency") && !o.Has("finalize-concurrency") && !o.Has("concurrency-mode") {
		return nil, cliErrorf("用法: agent update <节点> [--label 名称] [--child-concurrency 数量] [--object-concurrency 数量] [--scan-concurrency 数量] [--finalize-concurrency 数量|auto] [--concurrency-mode adaptive|manual] [--local-root 目录 ... | --clear-local-roots]")
	}
	if err := adminNodeAddress(o.Positionals[0]); err != nil {
		return nil, err
	}
	if o.Has("clear-local-roots") && o.Has("local-root") {
		return nil, cliErrorf("--local-root 和 --clear-local-roots 不能同时使用")
	}
	body := map[string]interface{}{}
	if o.Has("label") {
		label := strings.TrimSpace(o.Value("label"))
		if !utf8.ValidString(label) || len(label) > 128 || strings.ContainsAny(label, "\x00\r\n") {
			return nil, cliErrorf("节点名称不能超过 128 字节或包含换行")
		}
		body["label"] = label
	}
	if o.Has("local-root") || o.Has("clear-local-roots") {
		roots := []string{}
		seen := map[string]bool{}
		for _, root := range o.Values["local-root"] {
			if !agentAbsolutePath(root) || seen[root] {
				return nil, cliErrorf("登记目录必须是非重复的节点绝对路径: %s", root)
			}
			seen[root] = true
			roots = append(roots, root)
		}
		body["advertisedLocalRoots"] = roots
	}
	for _, field := range []struct {
		flag, key string
		max       int
	}{
		{"child-concurrency", "maxConcurrentChildren", 256}, {"object-concurrency", "objectsPerChild", 64}, {"scan-concurrency", "maxConcurrentScans", 16},
	} {
		if !o.Has(field.flag) {
			continue
		}
		value, err := strconv.Atoi(o.Value(field.flag))
		if err != nil || len(o.Values[field.flag]) != 1 || value < 1 || value > field.max {
			return nil, cliErrorf("--%s 必须是 1–%d 的整数", field.flag, field.max)
		}
		body[field.key] = value
	}
	if o.Has("concurrency-mode") {
		mode := o.Value("concurrency-mode")
		if len(o.Values["concurrency-mode"]) != 1 || mode != "adaptive" && mode != "manual" {
			return nil, cliErrorf("--concurrency-mode 必须是 adaptive 或 manual")
		}
		body["adaptiveConcurrency"] = mode == "adaptive"
	}
	if o.Has("finalize-concurrency") {
		raw := o.Value("finalize-concurrency")
		value, err := strconv.Atoi(raw)
		if len(o.Values["finalize-concurrency"]) != 1 || raw != "auto" && (err != nil || value < 1 || value > 128) {
			return nil, cliErrorf("--finalize-concurrency 必须是 auto 或 1–128 的整数")
		}
		if raw == "auto" {
			value = 0
		}
		body["maxConcurrentFinalizations"] = value
	}
	result, err := client.Put("/nodes/"+url.PathEscape(o.Positionals[0]), body)
	if err == nil {
		setCLISummary(result, nodeUpdatedSummary(client, o.Positionals[0], body))
	} else if masterRejectedConcurrency(body, err) {
		if _, ok := body["adaptiveConcurrency"]; ok {
			return result, cliErrorf("请升级 Master 后再切换传输并发模式。")
		}
		if _, ok := body["maxConcurrentFinalizations"]; ok {
			return result, cliErrorf("请升级 Master 后再设置确认并发。")
		}
		return result, cliErrorf("Master 版本较旧，不支持设置扫描并发；请先升级 Master。")
	}
	return result, err
}

// masterRejectedConcurrency reports a Master that predates the requested
// concurrency. It decodes a node change strictly and answers a field it does
// not know with its malformed-request message, in the language the CLI asked
// for. A current Master gives that answer only to a body that is not valid
// JSON of the expected types or exceeds its 16 KiB limit, which this command
// never sends otherwise.
func masterRejectedConcurrency(body map[string]interface{}, err error) bool {
	var problem *apiHTTPError
	_, scans := body["maxConcurrentScans"]
	_, confirmations := body["maxConcurrentFinalizations"]
	_, adaptive := body["adaptiveConcurrency"]
	if !scans && !confirmations && !adaptive || !errors.As(err, &problem) || problem.Status != http.StatusBadRequest {
		return false
	}
	if encoded, encodeErr := json.Marshal(body); encodeErr != nil || len(encoded) > 16*1024 {
		return false
	}
	switch problem.Message {
	case "Invalid JSON request", "JSON 请求格式无效", "JSON 要求の形式が無効です":
		return true
	}
	return false
}

// nodeUpdatedSummary confirms the fields a node update changed.
func nodeUpdatedSummary(client *ApiClient, node string, body map[string]interface{}) string {
	changes := []string{}
	for _, field := range []struct{ key, label string }{{"address", "节点标识"}, {"label", "名称"}, {"adaptiveConcurrency", "传输并发"}, {"maxConcurrentChildren", "子任务并发"}, {"objectsPerChild", "每个子任务的对象并发"}, {"maxConcurrentScans", "扫描并发"}, {"maxConcurrentFinalizations", "节点确认并发"}, {"advertisedLocalRoots", "登记目录"}} {
		value, ok := body[field.key]
		if !ok || field.key == "address" && value == node {
			continue
		}
		text := fmt.Sprint(value)
		switch v := value.(type) {
		case bool:
			if v {
				text = client.text("自适应")
			} else {
				text = client.text("手动")
			}
		case int:
			if field.key == "maxConcurrentFinalizations" && v == 0 {
				text = client.text("自动")
			}
		case []string:
			text = strings.Join(v, ", ")
			if len(v) == 0 {
				text = client.text("无")
			}
		case string:
			if v == "" {
				text = client.text("无")
			}
		}
		changes = append(changes, client.locale.format("%s：%s", client.text(field.label), text))
	}
	separator := map[cliLocale]string{localeEN: "; ", localeJA: "、"}[client.locale]
	if separator == "" {
		separator = "；"
	}
	return client.locale.format("节点 %s 已更新：%s", node, strings.Join(changes, separator))
}

// Paths belong to the Agent OS, which may differ from the CLI's OS.
func agentAbsolutePath(value string) bool {
	if value == "" || !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") {
		return true
	}
	if len(value) >= 3 && (value[0] >= 'A' && value[0] <= 'Z' || value[0] >= 'a' && value[0] <= 'z') && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		return true
	}
	if strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, "//") {
		parts := strings.Split(strings.ReplaceAll(value[2:], `\`, "/"), "/")
		return len(parts) >= 2 && parts[0] != "" && parts[0] != "." && parts[0] != "?" && parts[1] != ""
	}
	return false
}

func agentInviteStatus(client *ApiClient, args []string) (map[string]interface{}, error) {
	o, err := adminOptions(args, nil, nil, 1)
	if err != nil {
		return nil, err
	}
	id := o.Positionals[0]
	if len(id) == 0 || len(id) > 256 || strings.ContainsAny(id, "/\\?#% \t\r\n\x00") {
		return nil, cliErrorf("请指定加入邀请 ID，而不是加入链接或密钥")
	}
	for _, char := range id {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_') {
			return nil, cliErrorf("请指定加入邀请 ID，而不是加入链接或密钥")
		}
	}
	return client.Get("/agents/invitations/" + url.PathEscape(id))
}
