package main

import (
	"io"
	"regexp"
	"strings"
)

// noRoomNote is the Master's note that a node holds as many unfinished child
// tasks as it takes (internal/master noRoomMessage): a wait, not a failure.
var noRoomNote = regexp.MustCompile(`(?m)^Agent (.+) has no room for more unfinished child tasks for now \(stopped tasks count until deleted\); more work is sent as room frees$`)

// runtimeNoteSummary translates the waits the Master notes among a running
// task's runtime problems, or returns "" when there are none.
func runtimeNoteSummary(out io.Writer, text string) string {
	var notes []string
	for _, match := range noRoomNote.FindAllStringSubmatch(text, -1) {
		notes = append(notes, cliTextf(out, "执行节点 %s 暂时没有空位接收更多未完成的子任务（已停止任务的子任务在删除前也计入），有空位后继续下发", match[1]))
	}
	return strings.Join(notes, " ")
}
