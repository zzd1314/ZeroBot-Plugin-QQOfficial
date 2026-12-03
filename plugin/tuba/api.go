package tuba

// SearchItems 供其他插件复用的配件搜索入口（cat 为空表示全类别）
func SearchItems(keyword, cat string, limit int) []Item {
	return searchAll(keyword, cat, limit)
}

// ItemDetail 供其他插件复用的详情入口
func ItemDetail(it Item) (*Detail, error) {
	return getDetail(it)
}
