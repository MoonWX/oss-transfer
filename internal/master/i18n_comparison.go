package master

func init() {
	for en, text := range map[string][2]string{
		"Metadata comparison requires two storage buckets": {"元数据比对需要两个存储桶。请选择仅比较大小或 SHA-256。", "メタデータ比較には 2 つのバケットが必要です。サイズのみ、または SHA-256 を選択してください。"},
		"invalid comparison endpoint":                      {"请检查端点类型、目录和 URL 清单。", "端点の種類、ディレクトリと URL リストを確認してください。"},
		"invalid comparison filters":                       {"请检查对象筛选规则。", "オブジェクトフィルターを確認してください。"},
		"invalid comparison selection":                     {"请检查比对条件。", "比較条件を確認してください。"},
		"invalid comparison scope":                         {"请选择比对范围。", "比較範囲を選んでください。"},
		"Choose an execution node for the local directory": {"请选择本地目录所在的执行节点。", "ローカルディレクトリのある実行ノードを選択してください。"},
		"Selected comparison node is unavailable":          {"所选执行节点不可用。", "選択した実行ノードは利用できません。"},
		"Choose a node bound to this task":                 {"请选择该任务绑定的执行节点。", "このタスクに割り当てられた実行ノードを選択してください。"},
		"Task endpoints and filters cannot be overridden":  {"不能更改任务的端点和筛选条件。", "タスクの端点とフィルターは変更できません。"},
	} {
		apiMessages[en] = struct{ en, zh, ja string }{en, text[0], text[1]}
	}
}
