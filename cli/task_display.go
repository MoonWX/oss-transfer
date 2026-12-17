package main

import (
	"fmt"
	"io"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// cliConflictPolicyOption maps a --conflict value to the API policy.
func cliConflictPolicyOption(value string) (string, bool) {
	switch strings.ToLower(strings.ReplaceAll(value, "-", "_")) {
	case "skip":
		return "SKIP", true
	case "overwrite":
		return "OVERWRITE", true
	case "size", "overwrite_size":
		return "OVERWRITE_SIZE", true
	case "changed", "overwrite_changed":
		return "OVERWRITE_CHANGED", true
	}
	return "", false
}

func renderTaskHistoryPage(out io.Writer, data map[string]interface{}, action string) {
	if before := getInt(data, "nextBeforeId"); before > 0 {
		fmt.Fprintf(out, cliText(out, "更早记录：task %s --before-id %d（可沿用原有筛选参数）\n"), action, before)
	}
}

func renderSubtaskPage(out io.Writer, result map[string]interface{}) {
	page, ok := result["subtaskPage"].(map[string]interface{})
	if !ok {
		return
	}
	total, offset, limit := getInt(page, "totalCount"), getInt(page, "offset"), getInt(page, "limit")
	if getString(page, "order") == "priority" {
		if page["indexing"] == true {
			fmt.Fprintln(out, cliText(out, "正在整理子任务，请稍后重试。"))
			return
		}
		fmt.Fprint(out, cliTextf(out, "本页 %d 个子任务\n", len(objectList(result["children"]))))
		if cursor := getString(page, "nextCursor"); page["hasMore"] == true && cursor != "" && limit > 0 {
			command := fmt.Sprintf("task children %d --cursor %s --limit %d --order priority", getInt(page, "parentTaskId"), quoteTaskCursor(cursor), limit)
			if getString(page, "view") == "active" {
				command += " --active"
			}
			fmt.Fprintf(out, cliText(out, "下一页：%s\n"), command)
		}
		return
	}
	children := objectList(result["children"])
	active := getString(page, "view") == "active"
	switch {
	case active:
		// In the active view the Master reads the subtasks in progress after
		// child number --offset; totalCount counts those in progress, and
		// their numbers have gaps where subtasks finished.
		if len(children) > 0 {
			first, last := subtaskNumber(children[0]), subtaskNumber(children[len(children)-1])
			fmt.Fprint(out, cliTextf(out, "本页 %d 个进行中的子任务（编号 %d–%d），共 %d 个进行中\n", len(children), first, last, total))
		} else if total > 0 {
			fmt.Fprint(out, cliTextf(out, "编号 %d 之后没有进行中的子任务，共 %d 个进行中\n", offset, total))
		}
	case total > 0 && limit > 0:
		end := offset + limit
		if end > total {
			end = total
		}
		if len(children) == 0 || offset >= total {
			fmt.Fprintf(out, cliText(out, "此编号范围无记录，最大编号 %d\n"), total)
		} else {
			fmt.Fprintf(out, cliText(out, "子任务编号 %d–%d / %d\n"), offset+1, end, total)
		}
	}
	if page["hasMore"] == true && limit > 0 {
		parent := getInt(page, "parentTaskId")
		// The next page starts after the last child number this page read;
		// an older Master without nextOffset numbers pages by position.
		next := offset + limit
		if after := getInt(page, "nextOffset"); after > offset {
			next = after
		}
		command := fmt.Sprintf("task children %d --offset %d --limit %d", parent, next, limit)
		if getString(page, "order") == "id" {
			command += " --order id"
		}
		if getString(page, "view") == "active" {
			command += " --active"
		}
		fmt.Fprintf(out, cliText(out, "下一页：%s\n"), command)
	}
}

// subtaskNumber is a child's number within its parent: subtaskNumber, or the
// part after the dash of childTaskId (224-26).
func subtaskNumber(child map[string]interface{}) int {
	if number := getInt(child, "subtaskNumber"); number > 0 {
		return number
	}
	_, number, _ := strings.Cut(getString(child, "childTaskId"), "-")
	value, _ := strconv.Atoi(number)
	return value
}

func quoteTaskCursor(cursor string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(cursor, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(cursor, "'", "'\\''") + "'"
}

func cliTaskCount(task map[string]interface{}, key string) string {
	number, ok := cliNumeric(task[key])
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 || math.Trunc(number) != number {
		return "—"
	}
	return strconv.FormatFloat(number, 'f', 0, 64)
}

func cliTaskSize(task map[string]interface{}, key string) string {
	number, ok := cliNumeric(task[key])
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 || number >= math.MaxInt64 {
		return "—"
	}
	return formatSize(int64(number))
}

func cliTaskMetric(task map[string]interface{}, prefix string) string {
	return cliTaskCount(task, prefix+"Count") + " / " + cliTaskSize(task, prefix+"Size")
}

func cliTaskSpeed(task map[string]interface{}, key string) string {
	size := cliTaskSize(task, key)
	if size == "—" {
		return size
	}
	return size + "/s"
}

func cliTaskTimestamp(value interface{}) string {
	if text, ok := value.(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return cliLocalTime(parsed)
		}
		return text
	}
	if number, ok := cliNumeric(value); ok && !math.IsNaN(number) && !math.IsInf(number, 0) && number > 0 && number < math.MaxInt64 {
		return cliLocalTime(time.UnixMilli(int64(number)))
	}
	return ""
}

func cliTaskScopeFields(out io.Writer, task map[string]interface{}) [][2]string {
	fields := [][2]string{}
	endpoint, _ := task["sourceEndpoint"].(map[string]interface{})
	for _, field := range [][2]string{{"objectKey", "源对象 Key"}, {"prefix", "源前缀"}} {
		value := getString(task, field[0])
		if value == "" {
			value = getString(endpoint, field[0])
		}
		if value != "" {
			fields = append(fields, [2]string{field[1], value})
		}
	}
	if mapping, ok := task["keyMapping"].(map[string]interface{}); ok {
		for _, field := range [][2]string{{"mode", "目标命名"}, {"sourcePrefix", "替换源前缀"}, {"targetPrefix", "目标前缀"}, {"targetKey", "目标对象 Key"}} {
			if value, exists := mapping[field[0]].(string); exists {
				if value == "" {
					value = "\"\""
				} else if field[0] == "mode" {
					value = cliKeyMappingLabel(out, value)
				}
				fields = append(fields, [2]string{field[1], value})
			}
		}
	}
	for _, field := range [][2]string{{"targetRelativePath", "目标相对路径"}, {"dateAfter", "修改时间晚于"}, {"dateBefore", "修改时间早于"}} {
		if value := getString(task, field[0]); value != "" {
			fields = append(fields, [2]string{field[1], value})
		}
	}
	return fields
}
