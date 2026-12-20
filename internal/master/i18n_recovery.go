package master

func init() {
	for key, v := range map[string][2]string{
		errRecoverySelection.Error():       {"请选择 1 至 128 个已结束的单次任务，源端须为对象存储。", "オブジェクトストレージを転送元とする終了済みの単発タスクを 1～128 件選択してください。"},
		errRecoveryStale.Error():           {"任务结果或目标有变动，请重新预览。", "結果または転送先が変わりました。もう一度確認してください。"},
		errRecoveryIncomplete.Error():      {"扫描或结果不完整，请导出清单核对。", "スキャンまたは結果が不完全です。一覧を出力して確認してください。"},
		errRecoveryPath.Error():            {"部分对象名无法用作本地路径，请改用存储桶或导出清单。", "ローカルパスに使用できない名前があります。バケットを選択するか、一覧を出力してください。"},
		errRecoveryTarget.Error():          {"请检查补传目标和容量上限。", "転送先と容量の上限を確認してください。"},
		errRecoveryCollision.Error():       {"多个文件对应同一目标路径，请改用不同目录或存储桶。", "転送先のパスが重複しています。別のディレクトリやバケットを選択してください。"},
		errRecoverySize.Error():            {"一次最多分配 20 万个文件、64 MiB 路径文本，请分批操作或导出清单。", "一度に割り当てられるのは 20 万ファイル、パス合計 64 MiB までです。分割するか一覧を出力してください。"},
		errProbeUnavailable.Error():        {"请先升级执行节点以检查目标目录。", "転送先を確認するには、実行ノードを更新してください。"},
		"Cannot prepare the recovery list": {"未传清单导出失败，请检查 Master 的临时目录和可用空间。", "未転送一覧を出力できません。Master の一時ディレクトリと空き容量を確認してください。"},
		"Cannot create the recovery tasks": {"补传任务创建失败，请重新预览。", "再転送タスクを作成できません。もう一度確認してください。"},
	} {
		apiMessages[key] = struct{ en, zh, ja string }{key, v[0], v[1]}
	}
}
