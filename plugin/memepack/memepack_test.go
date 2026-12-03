package memepack

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FloatTech/gg"
)

func TestMain(m *testing.M) {
	// 渲染需要加载 data/Font 字体，把工作目录切到项目根
	if err := os.Chdir("../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// withTempDataFolder 把数据目录指向临时目录，避免污染 data/
func withTempDataFolder(t *testing.T) {
	t.Helper()
	old := dataFolder
	dataFolder = t.TempDir()
	t.Cleanup(func() { dataFolder = old })
}

// makePNGBytes 生成一张纯色 PNG 测试图
func makePNGBytes(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	ctx := gg.NewContext(w, h)
	ctx.SetColor(c)
	ctx.DrawRectangle(0, 0, float64(w), float64(h))
	ctx.Fill()
	buf := &bytes.Buffer{}
	if err := png.Encode(buf, ctx.Image()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSanitizeCategory(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{" 斗图 ", "斗图"},
		{"東方 Project", "東方 Project"},
		{"a/b", "ab"},
		{`a\b:c*d?e"f<g>h|i`, "abcdefghi"},
		{"[CQ]", "CQ"}, // 方括号被剥离后仍合法；但命令捕获层会拒绝纯 CQ 串的场景由长度兜底
		{"", ""},
		{"   ", ""},
		{"一二三四五六七八九十一二三四五六", "一二三四五六七八九十一二三四五六"}, // 16 字
		{"一二三四五六七八九十一二三四五六七", ""},                // 17 字超限
	}
	for _, tc := range cases {
		if got := sanitizeCategory(tc.in); got != tc.want {
			t.Errorf("sanitizeCategory(%q) = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestCommandRegexes(t *testing.T) {
	addCases := []struct {
		input string
		want  string // "" = 期望不匹配
	}{
		{"添加斗图表情包", "斗图"},
		{"添加斗图表情包[CQ:image,file=abc.image,url=https://example.com/x.jpg]", "斗图"},
		{"[CQ:reply,id=-12345]添加斗图表情包", "斗图"},
		{"[CQ:reply,id=123]添加斗图表情包[CQ:image,file=abc.image]", "斗图"},
		{"添加 東方 Project 表情包", " 東方 Project "},
		{"添加表情包", ""}, // 空分类名不匹配
		{"添加一个超过十六个字的超长分类名呀呀呀表情包", ""}, // 超长不匹配
		{"添加金表情表情包", "金表情"},            // 最短非贪婪：到第一个「表情包」为止
	}
	for _, tc := range addCases {
		m := reAdd.FindStringSubmatch(tc.input)
		got := ""
		if m != nil {
			got = m[1]
		}
		if got != tc.want {
			t.Errorf("reAdd(%q) = %q, 期望 %q", tc.input, got, tc.want)
		}
	}
	viewCases := []struct {
		input, want string
		wantNum     string
	}{
		{"查看斗图表情包", "斗图", ""},
		{"查看斗图表情包 1", "斗图", "1"},
		{"查看斗图表情包12", "斗图", "12"}, // 不打空格也能用
		{"[CQ:reply,id=9]查看斗图表情包 3", "斗图", "3"},
		{"查看表情包", "", ""},
		{"查看所有触发指令", "", ""}, // 不误触其它插件命令
	}
	for _, tc := range viewCases {
		m := reView.FindStringSubmatch(tc.input)
		got, gotNum := "", ""
		if m != nil {
			got, gotNum = m[1], m[2]
		}
		if got != tc.want || gotNum != tc.wantNum {
			t.Errorf("reView(%q) = (%q,%q), 期望 (%q,%q)", tc.input, got, gotNum, tc.want, tc.wantNum)
		}
	}
}

func TestSaveListNumbering(t *testing.T) {
	withTempDataFolder(t)
	cat := "斗图"
	for i := 0; i < 3; i++ {
		if _, err := saveMeme(cat, makePNGBytes(t, 30, 30, color.RGBA{R: uint8(i * 80), A: 255})); err != nil {
			t.Fatalf("saveMeme #%d: %v", i+1, err)
		}
	}
	items, err := listMemes(cat)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Num != 1 || items[1].Num != 2 || items[2].Num != 3 {
		t.Fatalf("编号错误: %+v", items)
	}
	// 模拟删除 002 后编号不回收，下一个应为 4
	if err = os.Remove(items[1].Path); err != nil {
		t.Fatal(err)
	}
	num, err := saveMeme(cat, makePNGBytes(t, 30, 30, color.RGBA{B: 200, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	if num != 4 {
		t.Errorf("删除后新编号 = %d, 期望 4", num)
	}
	items, _ = listMemes(cat)
	if len(items) != 3 || items[1].Num != 3 || items[2].Num != 4 {
		t.Errorf("排序错误: %+v", items)
	}
}

func TestSaveRejectsBadContent(t *testing.T) {
	withTempDataFolder(t)
	if _, err := saveMeme("测试", []byte("not an image")); err == nil {
		t.Error("非图片内容应报错")
	}
	big := make([]byte, maxBytesPerImage+1)
	if _, err := saveMeme("测试", big); err == nil {
		t.Error("超限内容应报错")
	}
	if _, err := saveMeme("测试", nil); err == nil {
		t.Error("空内容应报错")
	}
}

func TestListMemesEmptyCategory(t *testing.T) {
	withTempDataFolder(t)
	items, err := listMemes("不存在")
	if err != nil || len(items) != 0 {
		t.Errorf("不存在的分类应返回空列表与 nil 错误, got %v, %v", items, err)
	}
}

func TestRenderGridSmoke(t *testing.T) {
	withTempDataFolder(t)
	cat := "预览"
	for i := 0; i < 7; i++ {
		if _, err := saveMeme(cat, makePNGBytes(t, 60+10*i, 80, color.RGBA{R: uint8(30 * i), G: 120, B: 200, A: 255})); err != nil {
			t.Fatal(err)
		}
	}
	// 混入一张损坏图片验证占位符
	if err := os.WriteFile(filepath.Join(catDir(cat), "099.jpg"), []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	items, err := listMemes(cat)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 8 {
		t.Fatalf("条目数 = %d, 期望 8", len(items))
	}
	img, err := renderGrid(cat, items)
	if err != nil {
		t.Fatal(err)
	}
	buf := &bytes.Buffer{}
	if err = png.Encode(buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 5*1024 {
		t.Errorf("渲染输出过小: %d bytes", buf.Len())
	}
	if os.Getenv("MEMEPACK_PREVIEW") != "" {
		p := filepath.Join(os.TempDir(), "memepack_preview.png")
		if e := os.WriteFile(p, buf.Bytes(), 0644); e == nil {
			t.Logf("预览: %s", p)
		}
	}
}

func TestRenderGridLargeTier(t *testing.T) {
	withTempDataFolder(t)
	cat := "大分类"
	for i := 0; i < 65; i++ {
		if _, err := saveMeme(cat, makePNGBytes(t, 24, 24, color.RGBA{R: uint8(i * 3), G: uint8(i * 4), B: 90, A: 255})); err != nil {
			t.Fatal(err)
		}
	}
	items, _ := listMemes(cat)
	img, err := renderGrid(cat, items)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 800 {
		t.Errorf("大分类画布宽 = %d, 期望 ≥800", img.Bounds().Dx())
	}
	// 65 张 → 8 列档：9 行，行高 100+18
	if want := (65 + 7) / 8 * (100 + 18); img.Bounds().Dy() < want {
		t.Errorf("大分类画布高 = %d, 期望 ≥%d", img.Bounds().Dy(), want)
	}
}

func TestListRegex(t *testing.T) {
	cases := []struct {
		input   string
		wantCat string // "" = 期望不匹配
		wantArg string
	}{
		{"表情包列表斗图", "斗图", ""},
		{"表情包列表斗图 大小", "斗图", "大小"},
		{"表情包列表斗图 时间", "斗图", "时间"},
		{"表情包列表斗图 2页", "斗图", "2页"},
		{"表情包列表斗图 第3页", "斗图", "第3页"},
		{"表情包列表斗图 3", "斗图", "3"},
		{"表情包列表斗图 搜开心", "斗图", "搜开心"},
		{"表情包列表斗图 搜开心 时间", "斗图", "搜开心 时间"},
		{"表情包列表斗图 时间 2页", "斗图", "时间 2页"},
		{"表情包列表斗图 搜开心 大小 3页", "斗图", "搜开心 大小 3页"},
		{"[CQ:reply,id=5]表情包列表斗图 时间", "斗图", "时间"},
		{"表情包列表東方 Project", "東方 Project", ""},      // 非关键字尾参并入分类名
		{"表情包列表東方 Project 时间", "東方 Project", "时间"}, // 带空格分类名 + 尾参
		{"表情包列表", "", ""},                          // 空分类名不匹配
	}
	for _, tc := range cases {
		m := reList.FindStringSubmatch(tc.input)
		gotCat, gotArg := "", ""
		if m != nil {
			gotCat, gotArg = m[1], m[2]
		}
		if gotCat != tc.wantCat || gotArg != tc.wantArg {
			t.Errorf("reList(%q) = (%q,%q), 期望 (%q,%q)", tc.input, gotCat, gotArg, tc.wantCat, tc.wantArg)
		}
	}
}

func TestParseListArg(t *testing.T) {
	cases := []struct {
		arg      string
		wantSort string
		wantPage int
		wantKw   string
	}{
		{"", "", 1, ""},
		{"名称", "", 1, ""},
		{"文件名", "", 1, ""},
		{"按名称", "", 1, ""},
		{"大小", "size", 1, ""},
		{"按大小", "size", 1, ""},
		{"时间", "time", 1, ""},
		{"2页", "", 2, ""},
		{"第10页", "", 10, ""},
		{"7", "", 7, ""},
		{"搜开心", "", 1, "开心"},
		{"搜ABC", "", 1, "ABC"},
		{"搜", "", 1, ""},         // 裸「搜」无关键词，忽略
		{"大小 时间", "time", 1, ""}, // 后写的排序键生效
		{"搜开心 2页", "", 2, "开心"},
		{"搜开心 大小 3页", "size", 3, "开心"},
	}
	for _, tc := range cases {
		sortKey, page, kw := parseListArg(tc.arg)
		if sortKey != tc.wantSort || page != tc.wantPage || kw != tc.wantKw {
			t.Errorf("parseListArg(%q) = (%q,%d,%q), 期望 (%q,%d,%q)", tc.arg, sortKey, page, kw, tc.wantSort, tc.wantPage, tc.wantKw)
		}
	}
}

func TestPaginate(t *testing.T) {
	if s, e, p := paginate(36, 1); s != 0 || e != 36 || p != 1 {
		t.Errorf("paginate(36,1) = (%d,%d,%d), 期望 (0,36,1)", s, e, p)
	}
	if s, e, p := paginate(40, 1); s != 0 || e != 36 || p != 2 {
		t.Errorf("paginate(40,1) = (%d,%d,%d), 期望 (0,36,2)", s, e, p)
	}
	if s, e, p := paginate(40, 2); s != 36 || e != 40 || p != 2 {
		t.Errorf("paginate(40,2) = (%d,%d,%d), 期望 (36,40,2)", s, e, p)
	}
	if s, e, p := paginate(40, 99); s != 36 || e != 40 || p != 2 {
		t.Errorf("页码越界应收敛到末页: (%d,%d,%d)", s, e, p)
	}
}

func TestSortNamed(t *testing.T) {
	items := []namedItem{
		{memeItem: memeItem{Num: 1, Size: 30, Mod: time.Unix(100, 0)}, Name: "香蕉"},
		{memeItem: memeItem{Num: 2, Size: 20, Mod: time.Unix(300, 0)}, Name: "apple"},
		{memeItem: memeItem{Num: 3, Size: 10, Mod: time.Unix(200, 0)}, Name: "樱桃"},
	}
	// 名称 rune 序（字母顺序）：apple < 樱桃 < 香蕉
	sortNamed(items, "")
	if items[0].Num != 2 || items[1].Num != 3 || items[2].Num != 1 {
		t.Errorf("名称序错误: %v", []int{items[0].Num, items[1].Num, items[2].Num})
	}
	// 时间降序（新在前）：2(300) → 3(200) → 1(100)
	sortNamed(items, "time")
	if items[0].Num != 2 || items[1].Num != 3 || items[2].Num != 1 {
		t.Errorf("时间序错误: %v", []int{items[0].Num, items[1].Num, items[2].Num})
	}
	// 大小降序：1(30) → 2(20) → 3(10)
	sortNamed(items, "size")
	if items[0].Num != 1 || items[1].Num != 2 || items[2].Num != 3 {
		t.Errorf("大小序错误: %v", []int{items[0].Num, items[1].Num, items[2].Num})
	}
	// 同名时按编号升序稳定
	eq := []namedItem{
		{memeItem: memeItem{Num: 9, Size: 5}, Name: "同"},
		{memeItem: memeItem{Num: 4, Size: 5}, Name: "同"},
		{memeItem: memeItem{Num: 6, Size: 5}, Name: "同"},
	}
	sortNamed(eq, "")
	if eq[0].Num != 4 || eq[1].Num != 6 || eq[2].Num != 9 {
		t.Errorf("同名时应按编号升序: %v", []int{eq[0].Num, eq[1].Num, eq[2].Num})
	}
}

func TestRenderListViewSmoke(t *testing.T) {
	withTempDataFolder(t)
	cat := "列表预览"
	// 40 张命名 + 1 张未命名 + 1 张已命名的损坏图 → 41 个已命名条目 → 2 页
	for i := 0; i < 41; i++ {
		if _, err := saveMeme(cat, makePNGBytes(t, 90+i*5, 60, color.RGBA{R: uint8(i * 6), G: 130, B: 190, A: 255})); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(catDir(cat), "099.jpg"), []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := setName(cat, 99, "AAA损坏图"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 40; i++ {
		if err := setName(cat, i, fmt.Sprintf("名字%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	named := listNamed(cat)
	if len(named) != 41 {
		t.Fatalf("已命名条目数 = %d, 期望 41（未命名的第 41 张不应出现）", len(named))
	}
	sortNamed(named, "")
	start, end, pages := paginate(len(named), 1)
	if pages != 2 {
		t.Fatalf("页数 = %d, 期望 2", pages)
	}
	img, err := renderListView(cat, named[start:end], 1, pages,
		fmt.Sprintf("已命名 %d / 共 %d 张 · 总大小 %.2f MB · %s", len(named), len(named)+1, 1.23, sortLabel("")),
		fmt.Sprintf("发送「表情包列表%s 2页」查看下一页", cat))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 1100 {
		t.Errorf("列表画布宽 = %d, 期望 ≥1100", img.Bounds().Dx())
	}
	buf := &bytes.Buffer{}
	if err = png.Encode(buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 20*1024 {
		t.Errorf("渲染输出过小: %d bytes", buf.Len())
	}
	if os.Getenv("MEMEPACK_PREVIEW") != "" {
		p := filepath.Join(os.TempDir(), "memepack_list_preview.png")
		if e := os.WriteFile(p, buf.Bytes(), 0644); e == nil {
			t.Logf("预览: %s", p)
		}
	}
}

func TestSanitizeName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{" 开心猫 ", "开心猫"},
		{"开心猫[CQ:image,file=x.jpg,url=https://e.com/1]", "开心猫"}, // 粘连 CQ 码截断
		{"开心猫 [CQ:face,id=1]尾巴", "开心猫"},
		{"", ""},
		{"   ", ""},
		{"猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫", "猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫"}, // 24 字
		{"猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫猫", ""},                        // 25 字超限
	}
	for _, tc := range cases {
		if got := sanitizeName(tc.in); got != tc.want {
			t.Errorf("sanitizeName(%q) = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestNameRegexes(t *testing.T) {
	cases := []struct {
		input    string
		wantCat  string // "" = 期望不匹配
		wantNum  string
		wantName string
	}{
		{"命名斗图表情包 1 开心猫", "斗图", "1", "开心猫"},
		{"[CQ:reply,id=3]命名斗图表情包 12 开心猫", "斗图", "12", "开心猫"},
		{"命名斗图表情包 1 开心猫[CQ:image,file=x.jpg]", "斗图", "1", "开心猫[CQ:image,file=x.jpg]"}, // CQ 截断交给 sanitizeName
		{"命名斗图表情包1 开心猫", "斗图", "1", "开心猫"},                                            // 不打空格也能用
		{"命名金表情表情包 2 金金", "金表情", "2", "金金"},
		{"命名斗图表情包 1", "", "", ""},     // 缺名称不匹配
		{"命名表情包 1 猫", "", "", ""},     // 空分类名不匹配
		{"取消命名斗图表情包 1 猫", "", "", ""}, // 带尾巴不匹配
	}
	for _, tc := range cases {
		m := reName.FindStringSubmatch(tc.input)
		gotCat, gotNum, gotName := "", "", ""
		if m != nil {
			gotCat, gotNum, gotName = m[1], m[2], m[3]
		}
		if gotCat != tc.wantCat || gotNum != tc.wantNum || gotName != tc.wantName {
			t.Errorf("reName(%q) = (%q,%q,%q), 期望 (%q,%q,%q)", tc.input, gotCat, gotNum, gotName, tc.wantCat, tc.wantNum, tc.wantName)
		}
	}
	unCases := []struct {
		input   string
		wantCat string
		wantNum string
	}{
		{"取消命名斗图表情包 1", "斗图", "1"},
		{"[CQ:reply,id=3]取消命名斗图表情包 12", "斗图", "12"},
		{"取消命名斗图表情包", "", ""},
		{"取消命名表情包 1", "", ""},
	}
	for _, tc := range unCases {
		m := reUnname.FindStringSubmatch(tc.input)
		gotCat, gotNum := "", ""
		if m != nil {
			gotCat, gotNum = m[1], m[2]
		}
		if gotCat != tc.wantCat || gotNum != tc.wantNum {
			t.Errorf("reUnname(%q) = (%q,%q), 期望 (%q,%q)", tc.input, gotCat, gotNum, tc.wantCat, tc.wantNum)
		}
	}
}

func TestNamesPersistence(t *testing.T) {
	withTempDataFolder(t)
	cat := "命名持久化"
	if err := setName(cat, 1, "第一"); err != nil {
		t.Fatal(err)
	}
	if err := setName(cat, 2, "第二"); err != nil {
		t.Fatal(err)
	}
	if err := setName(cat, 1, "壹"); err != nil { // 覆盖旧名
		t.Fatal(err)
	}
	m := loadNames(cat)
	if len(m) != 2 || m["1"] != "壹" || m["2"] != "第二" {
		t.Fatalf("名称账本错误: %v", m)
	}
	removed, err := clearName(cat, 2)
	if err != nil || !removed {
		t.Fatalf("clearName(2) = (%v,%v), 期望 (true,nil)", removed, err)
	}
	if m = loadNames(cat); len(m) != 1 || m["1"] != "壹" {
		t.Fatalf("取消命名后账本错误: %v", m)
	}
	if removed, _ = clearName(cat, 99); removed {
		t.Error("对未命名的编号取消命名应返回 false")
	}
}

func TestListNamedAndFilter(t *testing.T) {
	withTempDataFolder(t)
	cat := "列表数据"
	for i := 0; i < 3; i++ {
		if _, err := saveMeme(cat, makePNGBytes(t, 30, 30, color.RGBA{R: uint8(i * 80), A: 255})); err != nil {
			t.Fatal(err)
		}
	}
	if err := setName(cat, 1, "开心猫"); err != nil {
		t.Fatal(err)
	}
	if err := setName(cat, 3, "sad dog"); err != nil {
		t.Fatal(err)
	}
	if err := setName(cat, 99, "孤儿"); err != nil { // 无对应文件的孤儿名称
		t.Fatal(err)
	}
	named := listNamed(cat)
	if len(named) != 2 {
		t.Fatalf("已命名条目数 = %d, 期望 2（孤儿名称与未命名项应跳过）", len(named))
	}
	if named[0].Num != 1 || named[0].Name != "开心猫" || named[1].Num != 3 || named[1].Name != "sad dog" {
		t.Fatalf("条目内容错误: %+v", named)
	}
	// 搜索筛选：大小写不敏感子串
	if got := filterNamed(named, "开心"); len(got) != 1 || got[0].Num != 1 {
		t.Errorf("搜「开心」应命中第 1 张: %+v", got)
	}
	if got := filterNamed(named, "DOG"); len(got) != 1 || got[0].Num != 3 {
		t.Errorf("搜索应大小写不敏感: %+v", got)
	}
	if got := filterNamed(named, ""); len(got) != 2 {
		t.Errorf("空关键词应返回全部: %d", len(got))
	}
	if got := filterNamed(named, "不存在"); len(got) != 0 {
		t.Errorf("无命中应返回空: %d", len(got))
	}
}

func TestListCatsRegex(t *testing.T) {
	cases := []struct {
		input  string
		wantOK bool
	}{
		{"表情包列表", true},
		{"表情包列表 ", true}, // 容忍尾随空白
		{"[CQ:reply,id=1]表情包列表", true},
		{"表情包列表斗图", false}, // 带分类走 reList
		{"表情包列表 大小", false},
		{"查看表情包", false},
	}
	for _, tc := range cases {
		if got := reListCats.MatchString(tc.input); got != tc.wantOK {
			t.Errorf("reListCats(%q) = %v, 期望 %v", tc.input, got, tc.wantOK)
		}
	}
}

func TestCatStats(t *testing.T) {
	withTempDataFolder(t)
	// 两个分类：斗图 3 张命名 2 张；表情 1 张未命名；外加一个空文件夹应被跳过
	for i := 0; i < 3; i++ {
		if _, err := saveMeme("斗图", makePNGBytes(t, 30, 30, color.RGBA{R: uint8(i * 80), A: 255})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := saveMeme("表情", makePNGBytes(t, 30, 30, color.RGBA{B: 200, A: 255})); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(catDir("空分类"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := setName("斗图", 1, "开心猫"); err != nil {
		t.Fatal(err)
	}
	if err := setName("斗图", 2, "sad dog"); err != nil {
		t.Fatal(err)
	}
	cats := catStats()
	if len(cats) != 2 {
		t.Fatalf("分类数 = %d, 期望 2（空文件夹应跳过）", len(cats))
	}
	// 按名称排序：斗图 < 表情（byte 序）
	if cats[0].Name != "斗图" || cats[1].Name != "表情" {
		t.Fatalf("分类排序错误: %v", []string{cats[0].Name, cats[1].Name})
	}
	if cats[1].Total != 1 || cats[1].Named != 0 {
		t.Errorf("「表情」统计错误: %+v", cats[1])
	}
	if cats[0].Total != 3 || cats[0].Named != 2 || cats[0].Size <= 0 {
		t.Errorf("「斗图」统计错误: %+v", cats[0])
	}
}

// TestAlphaBlendSafe 半透明混合回归：合法 premultiplied 低 alpha 黑叠白底应为浅灰，
// 防止再次出现「半透明色渲染成黑块」的 fork 坑（投影/徽标依赖此行为）
func TestAlphaBlendSafe(t *testing.T) {
	c := gg.NewContext(10, 10)
	c.SetColor(color.RGBA{255, 255, 255, 255})
	c.DrawRectangle(0, 0, 10, 10)
	c.Fill()
	c.SetColor(color.RGBA{0, 0, 0, 0x28}) // 16% 黑
	c.DrawRectangle(0, 0, 10, 10)
	c.Fill()
	pix := c.Image().At(5, 5).(color.RGBA)
	if pix.R > 240 || pix.R < 150 {
		t.Errorf("半透明混合异常, 期望约 215 灰: %+v", pix)
	}
}

// TestSharpThumbUpscale 小源图放大路径：走锐化补偿后尺寸仍精确
func TestSharpThumbUpscale(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 12, 12))
	out := roundedThumbRect(src, 100, 100, 8)
	if out.Bounds().Dx() != 100 || out.Bounds().Dy() != 100 {
		t.Errorf("放大缩略图尺寸 = %dx%d, 期望 100x100", out.Bounds().Dx(), out.Bounds().Dy())
	}
}

func TestRenderCatsViewSmoke(t *testing.T) {
	withTempDataFolder(t)
	cats := []catStat{
		{Name: "斗图", Total: 12, Named: 5, Size: 1024 * 1024},
		{Name: "東方 Project", Total: 3, Named: 1, Size: 2048},
		{Name: "一个特别特别特别长的分类名称测试截断", Total: 7, Named: 7},
	}
	img, err := renderCatsView(cats, "共 3 个分类 · 合计 22 张", "发送「表情包列表分类名」查看该分类的已命名列表")
	if err != nil {
		t.Fatal(err)
	}
	// 3 个分类 → 4 列 1 行，画布高应紧凑（远小于两行的高度；2x 超采样口径）
	if img.Bounds().Dy() > 800 {
		t.Errorf("总览画布高 = %d, 期望 ≤800", img.Bounds().Dy())
	}
	buf := &bytes.Buffer{}
	if err = png.Encode(buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 10*1024 {
		t.Errorf("渲染输出过小: %d bytes", buf.Len())
	}
	if os.Getenv("MEMEPACK_PREVIEW") != "" {
		p := filepath.Join(os.TempDir(), "memepack_cats_preview.png")
		if e := os.WriteFile(p, buf.Bytes(), 0644); e == nil {
			t.Logf("预览: %s", p)
		}
	}
}
