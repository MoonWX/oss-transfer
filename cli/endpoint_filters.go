package main

var filterFlags = []struct{ flag, action, kind string }{
	{"include", "INCLUDE", "GLOB"}, {"exclude", "EXCLUDE", "GLOB"},
	{"include-regex", "INCLUDE", "REGEX"}, {"exclude-regex", "EXCLUDE", "REGEX"},
	{"include-prefix", "INCLUDE", "PREFIX"}, {"exclude-prefix", "EXCLUDE", "PREFIX"},
}

func isFilterFlag(name string) bool {
	for _, f := range filterFlags {
		if name == f.flag {
			return true
		}
	}
	return false
}

func addObjectFilters(row map[string]interface{}, opts commandOptions) error {
	var filters []interface{}
	for _, f := range filterFlags {
		for _, pattern := range opts.Values[f.flag] {
			if pattern == "" {
				return cliErrorf("--%s 不能为空", f.flag)
			}
			filters = append(filters, map[string]interface{}{"action": f.action, "type": f.kind, "pattern": pattern})
		}
	}
	if len(filters) > 0 {
		row["filters"] = filters
	}

	return nil
}
