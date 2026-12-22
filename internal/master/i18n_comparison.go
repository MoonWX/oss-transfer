package master

func init() {
	for en, text := range map[string][2]string{
		errComparisonBatchLimit.Error():                         {"单次最多比对 1,024 个任务或目标，请分批选择。", "1 回に選択できるタスクまたは転送先は 1,024 件までです。分けて選択してください。"},
		"Recovery assignments are incomplete or still changing": {"补传尚未结束或清单不完整，无法核对全部目标。", "再転送が進行中か、マニフェストが不完全です。すべての転送先を比較できません。"},
		comparisonPlanChanged:                                   {"比对范围或进度已变化，请刷新后重试。", "比較範囲または進捗が変わりました。更新してから再試行してください。"},
		"Use the recovery comparison plan for this task":        {"此任务有补传记录，请从原任务比对各目标。", "再転送の記録があります。元のタスクから各転送先を比較してください。"},
		"Comparison manifests are missing or inconsistent":      {"补传清单缺失或不一致，未执行比对。", "再転送のマニフェストが見つからないか、一致しないため、比較を中止しました。"},
		"Metadata comparison requires two storage buckets":      {"元数据比对需要两个存储桶。请选择仅比较大小或 SHA-256。", "メタデータ比較には 2 つのバケットが必要です。サイズのみ、または SHA-256 を選択してください。"},
		"invalid comparison endpoint":                           {"请检查端点类型、目录和 URL 清单。", "端点の種類、ディレクトリと URL リストを確認してください。"},
		"invalid comparison filters":                            {"请检查对象筛选规则。", "オブジェクトフィルターを確認してください。"},
		"invalid comparison selection":                          {"请检查比对条件。", "比較条件を確認してください。"},
		"invalid comparison scope":                              {"请选择比对范围。", "比較範囲を選んでください。"},
		"Choose an execution node for the local directory":      {"请选择本地目录所在的执行节点。", "ローカルディレクトリのある実行ノードを選択してください。"},
		"Selected comparison node is unavailable":               {"所选执行节点不可用。", "選択した実行ノードは利用できません。"},
		"Choose a node bound to this task":                      {"请选择该任务绑定的执行节点。", "このタスクに割り当てられた実行ノードを選択してください。"},
		"Task endpoints and filters cannot be overridden":       {"不能更改任务的端点和筛选条件。", "タスクの端点とフィルターは変更できません。"},
	} {
		apiMessages[en] = struct{ en, zh, ja string }{en, text[0], text[1]}
	}
}
