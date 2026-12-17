package main

import (
	"fmt"
	"regexp"
	"strings"
)

var callbackRule = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var callbackSecret = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

const callbackTokenHeader = "X-Oss-Transfer-Token"

// The CLI is built independently of the Master. Allow only known credential
// locations and validate the exact relative path before printing any secret.
func callbackAuth(provider string) string {
	switch provider {
	case "aws", "volcengine", "tencent", "huawei", "minio", "seaweedfs", "s3", "cloudflare", "backblaze", "oracle", "webhook":
		return "header"
	case "jdcloud", "aliyun", "baidu", "ksyun", "qiniu", "ceph", "gcs", "azure":
		return "path"
	}
	return ""
}

func taskCallback(client *ApiClient, args []string) (map[string]interface{}, error) {
	if len(args) < 2 {
		return nil, cliErrorf("请指定 callback create、status、rotate 或 disable 和任务 ID")
	}
	action := args[0]
	var values, flags []string
	switch action {
	case "status":
	case "create", "rotate":
		values = []string{"rule-id", "master-url"}
		if action == "create" {
			values = append(values, "provider")
		}
	case "disable":
	default:
		return nil, cliErrorf("请指定 callback create、status、rotate 或 disable 和任务 ID")
	}
	if action == "rotate" || action == "disable" {
		flags = []string{"yes"}
	}
	o, err := adminOptions(args[1:], values, flags, 1)
	if err != nil {
		return nil, err
	}
	id, err := taskID(o.Positionals[0])
	if err != nil {
		return nil, err
	}
	if len(flags) > 0 {
		if err := adminConfirmed(o); err != nil {
			return nil, err
		}
	}
	endpoint := fmt.Sprintf("/tasks/%d/callback", id)
	provider := "jdcloud"
	if o.Has("provider") {
		provider = o.Value("provider")
		if callbackAuth(provider) == "" {
			return nil, cliErrorf("不支持该事件来源")
		}
		if provider != "jdcloud" && o.Has("rule-id") {
			return nil, cliErrorf("--rule-id 仅适用于京东云")
		}
	}
	var origin string
	if action == "create" || action == "rotate" {
		origin, err = invitationMasterURL(client, o)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(origin, "?#,") {
			return nil, cliErrorf("--%s 须为不含路径的 HTTP 或 HTTPS 地址", "master-url")
		}
		if o.Has("rule-id") && !callbackRule.MatchString(o.Value("rule-id")) {
			return nil, cliErrorf("通知规则 ID 无效")
		}
	}
	invalid := func() (map[string]interface{}, error) {
		return nil, cliErrorf("回调设置未确认，请用 callback status 核对")
	}
	change := map[string]any{"action": action}
	rule := fmt.Sprintf("oss-transfer-%d", id)
	if action != "create" {
		result, err := client.Get(endpoint)
		if err != nil {
			return result, err
		}
		data := responseData(result)
		enabled, ok := data["enabled"].(bool)
		provider = getString(data, "provider")
		if !ok || result["success"] != true || callbackAuth(provider) == "" || data["path"] != nil || data["headerValue"] != nil || data["url"] != nil {
			return invalid()
		}
		if !enabled {
			if action == "rotate" {
				return nil, cliErrorf("未配置事件回调")
			}
			setCLISummary(result, client.text("未配置事件回调"))
			return result, nil
		}
		binding, _ := data["callback"].(map[string]any)
		current := getString(binding, "id")
		rule = getString(binding, "ruleId")
		if current == "" || provider == "jdcloud" && !callbackRule.MatchString(rule) || provider != "jdcloud" && rule != "" {
			return invalid()
		}
		if action == "status" {
			setCLISummary(result, client.locale.format("来源 %s  接收 %d  忽略 %d", callbackLabel(provider, rule), getInt(binding, "accepted"), getInt(binding, "ignored")))
			return result, nil
		}
		change["expectedId"] = current
	}
	if provider != "jdcloud" {
		if o.Has("rule-id") {
			return nil, cliErrorf("--rule-id 仅适用于京东云")
		}
		rule = ""
		change["provider"] = provider
	} else if action != "disable" {
		if o.Has("rule-id") {
			rule = o.Value("rule-id")
		}
		change["ruleId"] = rule
	}
	result, err := client.Post(endpoint, change)
	if err != nil {
		return result, err
	}
	data := responseData(result)
	if result["success"] != true || action != "disable" && data["provider"] != provider || data["enabled"] != (action != "disable") {
		return invalid()
	}
	if action == "disable" {
		setCLISummary(result, client.text("回调已停用，请移除源桶对应规则"))
		return result, nil
	}
	binding, _ := data["callback"].(map[string]any)
	path := getString(data, "path")
	base := fmt.Sprintf("/api/hooks/%s/%d", provider, id)
	if getString(binding, "ruleId") != rule || getString(binding, "id") == "" {
		return invalid()
	}
	summary := []string{client.locale.format("来源 %s  接收 %d  忽略 %d", callbackLabel(provider, rule), 0, 0)}
	if callbackAuth(provider) == "header" {
		value := getString(data, "headerValue")
		if path != base || data["headerName"] != callbackTokenHeader || !callbackSecret.MatchString(value) {
			return invalid()
		}
		header := callbackTokenHeader + ": " + value
		if provider == "minio" || provider == "seaweedfs" {
			header = "Authorization: Bearer " + value
		}
		summary = append(summary, client.text("回调密钥仅显示一次，请妥善保管。"), origin+path, header)
	} else {
		secret, ok := strings.CutPrefix(path, base+"/")
		if !ok || !callbackSecret.MatchString(secret) || data["headerValue"] != nil || data["headerName"] != nil {
			return invalid()
		}
		summary = append(summary, client.text("回调地址仅显示一次，请妥善保管。"), origin+path)
	}
	data["url"] = origin + path
	setCLISummary(result, append(summary, client.text("请确认云端可访问此地址。建议使用 HTTPS。"))...)
	return result, nil
}

func callbackLabel(provider, rule string) string {
	if rule != "" {
		return provider + " / " + rule
	}
	return provider
}
