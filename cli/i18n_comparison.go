package main

func init() {
	for key, text := range map[string][2]string{
		"仅比较大小":                                 {"Size only", "サイズのみ"},
		"比对并发数":                                 {"Concurrent checks", "比較の並列数"},
		"已忽略目标端多出的对象。":                          {"Objects found only at the destination are ignored.", "転送先にのみ存在するオブジェクトを無視します。"},
		"大小相同的文件，内容也可能不同。":                      {"Equal sizes can hide different content.", "同じサイズでも内容が異なる場合があります。"},
		"没有符合比对条件的对象。":                          {"No objects matched the comparison criteria.", "比較条件に一致するオブジェクトはありません。"},
		"--task-id 不能覆盖端点、范围或筛选条件":              {"With --task-id, keep the task endpoints, scope and filters.", "--task-id ではタスクのエンドポイント、範囲とフィルターは変更できません。"},
		"--mode、--size-only 和 --download 只能选一个": {"Choose one of --mode, --size-only and --download", "--mode、--size-only、--download のいずれかを指定してください"},
		"比对方式须为 metadata、size-only 或 content":   {"Choose metadata, size-only or content", "metadata、size-only、content のいずれかを指定してください"},
		"元数据比对需要两个存储桶":                          {"Metadata comparison requires two buckets", "メタデータ比較には 2 つのバケットが必要です"},
		"--checkers 须为 1 至 64 的整数":              {"--checkers must be an integer from 1 to 64", "--checkers は 1～64 の整数で指定してください"},
		"比对本地目录需要 --node":                       {"Use --node to choose the node for local paths", "ローカルパスには --node を指定してください"},
		"每端只能选择一种存储类型":                          {"Choose one storage type for each side", "各エンドポイントに 1 つの種類を指定してください"},
		"--%s 需要执行节点上的绝对路径":                     {"--%s requires an absolute path on the execution node", "--%s には実行ノード上の絶対パスが必要です"},
	} {
		cliMessages[key] = text
	}
}
