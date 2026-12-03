// Package shindan 本地趣味占卜
//
// 结果由本地题库按「名字 + 日期」确定性生成，不依赖任何外部网站。
package shindan

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"strings"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
)

// divination 一种占卜玩法
type divination struct {
	key     string
	title   string
	aliases []string
	gen     func(*rand.Rand, string) string
}

var divinations = []divination{
	{key: "girl", title: "今天是什么少女", gen: genGirl},
	{key: "persona", title: "人设生成", gen: genPersona},
	{key: "chuuni", title: "中二称号", gen: genChuuni},
	{key: "isekai", title: "异世界转生", gen: genIsekai},
	{key: "magic", title: "魔法人生", gen: genMagic},
	{key: "waifu", title: "抽老婆", aliases: []string{"今日老婆"}, gen: genWaifu},
	{key: "shipgirl", title: "抽舰娘", gen: genShipgirl},
	{key: "gundam", title: "抽高达", gen: genGundam},
	{key: "spirit", title: "英灵召唤", gen: genSpirit},
	{key: "moe", title: "卖萌", gen: genMoe},
	{key: "eroge", title: "黄油角色", gen: genEroge},
}

func init() {
	var help strings.Builder
	help.WriteString("- 占卜列表\n")
	for _, d := range divinations {
		help.WriteString("- " + d.title + " [名字]\n")
	}
	help.WriteString("名字省略时使用你的群昵称")

	engine := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Brief:            "趣味占卜（本地题库）",
		Help:             help.String(),
	})

	engine.OnPrefix("占卜列表").SetBlock(true).Handle(func(ctx *zero.Ctx) {
		ctx.SendChain(message.Text(listText()))
	})

	for _, d := range divinations {
		d := d
		h := handleDivination(d)
		engine.OnPrefix(d.title).SetBlock(true).Limit(ctxext.LimitByUser).Handle(h)
		for _, alias := range d.aliases {
			alias := alias
			engine.OnPrefix(alias).SetBlock(true).Limit(ctxext.LimitByUser).Handle(h)
		}
	}
}

func listText() string {
	var b strings.Builder
	b.WriteString("【占卜列表】\n")
	for _, d := range divinations {
		b.WriteString("- " + d.title + " [名字]\n")
	}
	b.WriteString("\n用法：命令前缀 + 占卜名 + 名字，例如\n")
	b.WriteString("/今天是什么少女 小明\n")
	b.WriteString("不写名字时使用你的群昵称。\n")
	b.WriteString("结果由本地题库生成，仅供娱乐。")
	return b.String()
}

func handleDivination(d divination) func(*zero.Ctx) {
	return func(ctx *zero.Ctx) {
		name, _ := ctx.State["args"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			name = strings.TrimSpace(ctx.NickName())
		}
		if name == "" {
			name = "无名旅人"
		}
		rng := rand.New(rand.NewSource(seedOf(d.key, name)))
		ctx.SendChain(message.Text(d.gen(rng, name)))
	}
}

// seedOf 用「玩法 + 名字 + 日期」生成种子，保证同一天同一名字结果一致。
func seedOf(kind, name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(name))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(time.Now().Format("20060102")))
	return int64(h.Sum64())
}

func pick(r *rand.Rand, list []string) string {
	return list[r.Intn(len(list))]
}

func header(title, name string) string {
	return fmt.Sprintf("【%s】%s\n", title, name)
}

func genGirl(r *rand.Rand, name string) string {
	return header("今天是什么少女", name) + fmt.Sprintf(
		"今天的你是「%s」少女\n属性：%s\n口头禅：%s\n幸运物：%s\n相性：%s",
		pick(r, girlRoles), pick(r, girlTraits), pick(r, girlLines), pick(r, girlItems), pick(r, girlMatch),
	)
}

func genPersona(r *rand.Rand, name string) string {
	return header("人设生成", name) + fmt.Sprintf(
		"称号：%s\n职业：%s\n属性：%s\n武器：%s\n弱点：%s\n口头禅：%s",
		pick(r, personaTitles), pick(r, personaJobs), pick(r, elements), pick(r, personaWeapons), pick(r, personaWeak), pick(r, personaLines),
	)
}

func genChuuni(r *rand.Rand, name string) string {
	return header("中二称号", name) + fmt.Sprintf(
		"「%s%s%s」\n必杀技：%s\n等级：%s\n危险度：%s",
		pick(r, chuuniPre), pick(r, chuuniMid), pick(r, chuuniLatin), pick(r, chuuniSkills), pick(r, chuuniLevels), pick(r, chuuniDanger),
	)
}

func genIsekai(r *rand.Rand, name string) string {
	return header("异世界转生", name) + fmt.Sprintf(
		"转生世界：%s\n种族：%s\n职业：%s\n技能：%s\n外挂：%s\n队友：%s",
		pick(r, isekaiWorlds), pick(r, isekaiRaces), pick(r, isekaiJobs), pick(r, isekaiSkills), pick(r, isekaiCheats), pick(r, isekaiMates),
	)
}

func genMagic(r *rand.Rand, name string) string {
	return header("魔法人生", name) + fmt.Sprintf(
		"魔法属性：%s\n流派：%s\n等级：%s\n得意魔法：%s\n副作用：%s",
		pick(r, elements), pick(r, magicSchools), pick(r, magicRanks), pick(r, magicSpells), pick(r, magicSideEffects),
	)
}

func genWaifu(r *rand.Rand, name string) string {
	return header("抽老婆", name) + fmt.Sprintf(
		"今天抽到的老婆：%s\n属性：%s\n爱好：%s\n好感度：%s\n台词：%s",
		pick(r, waifuNames), pick(r, waifuTraits), pick(r, waifuHobbies), pick(r, waifuAffection), pick(r, waifuLines),
	)
}

func genShipgirl(r *rand.Rand, name string) string {
	return header("抽舰娘", name) + fmt.Sprintf(
		"舰名：%s\n舰种：%s\n装备：%s\n性格：%s\n台词：%s",
		pick(r, shipNames), pick(r, shipTypes), pick(r, shipEquips), pick(r, shipTraits), pick(r, shipLines),
	)
}

func genGundam(r *rand.Rand, name string) string {
	return header("抽高达", name) + fmt.Sprintf(
		"机体：%s\n世界观：%s\n武装：%s\n特殊系统：%s\n驾驶员适性：%s",
		pick(r, gundamModels), pick(r, gundamSeries), pick(r, gundamWeapons), pick(r, gundamSystems), pick(r, gundamAptitudes),
	)
}

func genSpirit(r *rand.Rand, name string) string {
	return header("英灵召唤", name) + fmt.Sprintf(
		"职阶：%s\n真名：%s\n宝具：%s\n阵营：%s\n参数：%s",
		pick(r, spiritClasses), pick(r, spiritNames), pick(r, spiritNoblePhantasms), pick(r, spiritAlignments), pick(r, spiritParams),
	)
}

func genMoe(r *rand.Rand, name string) string {
	return header("卖萌", name) + fmt.Sprintf(
		"动作：%s\n台词：%s\n萌度：%s\n围观群众：%s",
		pick(r, moeActions), pick(r, moeLines), pick(r, moeLevels), pick(r, moeReactions),
	)
}

func genEroge(r *rand.Rand, name string) string {
	return header("黄油角色", name) + fmt.Sprintf(
		"角色定位：%s\n属性：%s\n路线：%s\n台词：%s\n攻略难度：%s",
		pick(r, erogeRoles), pick(r, waifuTraits), pick(r, erogeRoutes), pick(r, erogeLines), pick(r, erogeDifficulty),
	)
}

var (
	girlRoles = []string{
		"傲娇管家", "元气剑士", "三无图书委员", "腹黑大小姐",
		"天然呆巫女", "热血体育生", "神秘转学生", "慵懒咖啡店店员",
	}
	girlTraits = []string{
		"今天格外怕生", "今天意外地坦率", "今天充满干劲", "今天有点想撒娇",
		"今天毒舌属性全开", "今天运气爆棚", "今天容易犯困", "今天特别黏人",
	}
	girlLines = []string{
		"「才、才不是特意等你呢！」", "「今天的我，好像有点不一样？」", "「陪我一会儿，就一会儿。」",
		"「别误会，我只是顺手而已。」", "「哇——今天也要元气满满！」", "「……盯——」",
		"「请、请多指教。」", "「哼哼，夸我吧。」",
	}
	girlItems = []string{
		"草莓牛奶", "樱花发夹", "旧怀表", "猫耳发箍",
		"手写便签", "薄荷糖", "四叶草", "游戏机",
	}
	girlMatch = []string{
		"猫", "甜食", "下雨天", "旧书店",
		"音乐", "毛绒玩具", "深夜", "向日葵",
	}

	personaTitles = []string{
		"星海拾荒者", "深夜书店老板", "机械鸟饲养员", "雨巷侦探",
		"云端邮差", "废墟园艺师", "月面调酒师", "纸飞机设计师",
	}
	personaJobs = []string{
		"游侠", "炼金术士", "占星师", "机械师",
		"吟游诗人", "守卫", "情报贩子", "见习魔法师",
	}
	elements       = []string{"风", "火", "水", "雷", "光", "暗", "土", "冰"}
	personaWeapons = []string{
		"会发光的短杖", "生锈的钥匙剑", "装不满的弹弓", "祖传平底锅",
		"折扇", "齿轮长枪", "玻璃匕首", "唱片飞轮",
	}
	personaWeak = []string{
		"甜食", "毛茸茸", "打雷", "迟到",
		"被夸奖", "辣味", "可爱的东西", "安静的房间",
	}
	personaLines = []string{
		"「问题不大，先喝杯茶。」", "「这个交给我，大概。」", "「别怕，我认识路……应该。」",
		"「计划很简单：随机应变。」", "「我从不失手——除非意外。」", "「要一起走吗？」",
		"「今天也在努力营业。」", "「秘密要好好保管。」",
	}

	chuuniPre   = []string{"暗黑", "终焉", "虚空", "逆焰", "永夜", "苍穹", "血月", "星蚀"}
	chuuniMid   = []string{"支配者", "观测者", "断罪者", "流浪者", "追忆者", "缔造者", "守望者", "审判者"}
	chuuniLatin = []string{
		"Nocturne", "Abyss", "Requiem", "Eclipse", "Genesis", "Phantom", "Ragnarok", "Aether",
	}
	chuuniSkills = []string{
		"把整个世界调成静音", "用影子写一封没地址的信", "让时间在指尖停顿三秒", "召唤一只不存在的黑猫",
		"在雨里点燃蓝色的火", "把月亮折进口袋", "让所有谎言现出原形", "用一句话终结尴尬",
	}
	chuuniLevels = []string{"999级", "七阶", "深渊级", "不可观测级", "传说级", "隐藏BOSS级", "满级", "？？？级"}
	chuuniDanger = []string{"低", "中", "高", "极高", "无法评估", "别问", "危险", "安全（大概）"}

	isekaiWorlds = []string{
		"剑与魔法的王国", "蒸汽与齿轮的都市", "漂浮在云海上的群岛", "永夜的森林",
		"被海水淹没的旧世界", "龙与废墟的大陆", "时间停止的学院", "机器神灵的荒野",
	}
	isekaiRaces  = []string{"人类", "精灵", "兽人", "龙裔", "机械生命", "幽灵", "半神", "史莱姆"}
	isekaiJobs   = []string{"勇者", "魔王候补", "炼金术士", "召唤师", "情报商", "图书管理员", "赏金猎人", "面包师"}
	isekaiSkills = []string{
		"无限存档", "一眼看穿谎言", "与动物对话", "把水变成咖啡",
		"每天重置一次好运", "徒手拆机甲", "听懂风的语言", "召唤便利贴",
	}
	isekaiCheats = []string{
		"失败自动重来", "永远能找到座位", "攻击附带睡眠效果", "背包无限大",
		"每天一次预知", "不会被雨淋湿", "说话自带字幕", "迷路时自动回家",
	}
	isekaiMates = []string{
		"话很多的精灵剑士", "沉默的机械随从", "爱吃甜食的龙", "迷路的魔王",
		"会说话的猫", "退休的勇者", "健忘的巫女", "一株会鼓掌的草",
	}

	magicSchools = []string{"元素派", "召唤派", "符文派", "炼金派", "时空派", "幻术派", "治愈派", "咒术派"}
	magicRanks   = []string{"见习", "初级", "中级", "上级", "特级", "圣级", "神话级", "未知"}
	magicSpells  = []string{
		"把雨滴变成星星", "让影子替你跑腿", "把一句话变成炸弹", "召唤会吐槽的使魔",
		"在三秒内读完一本书", "让地面开出花", "把声音冻成冰", "用一个响指换装",
	}
	magicSideEffects = []string{
		"施法后会打嗝", "消耗甜食而不是魔力", "每次成功都会下雨", "头发会变成白色三分钟",
		"需要大声念出羞耻台词", "施法后想睡觉", "会吸引附近的猫", "效果随机加倍或减半",
	}

	waifuNames = []string{
		"星野澪", "月城绫", "白河结衣", "天宫遥", "神崎葵", "雨宫结奈", "东云诗织", "七濑真昼",
	}
	waifuTraits    = []string{"傲娇", "温柔", "元气", "三无", "腹黑", "天然", "姐姐系", "小恶魔"}
	waifuHobbies   = []string{"做甜点", "看书", "打游戏", "散步", "拍照", "弹吉他", "养猫", "睡觉"}
	waifuAffection = []string{"30%", "55%", "72%", "88%", "99%", "120%（溢出）", "15%", "100%"}
	waifuLines     = []string{
		"「今天也一起回家吧？」", "「才没有在等你。」", "「给你，我做的点心。」", "「陪我看完这集就睡。」",
		"「你刚才是不是看别人了？」", "「……谢谢。」", "「明天见。」", "「别走那么快。」",
	}

	shipNames  = []string{"白露", "朝潮", "初霜", "霞", "霰", "敷波", "绫波", "晓"}
	shipTypes  = []string{"驱逐舰", "轻巡洋舰", "重巡洋舰", "战列舰", "航空母舰", "潜水舰", "补给舰", "工作舰"}
	shipEquips = []string{
		"三联装鱼雷", "深水炸弹", "九一式穿甲弹", "零式水上侦察机",
		"声呐", "应急修理要员", "强化型锅炉", "对空电探",
	}
	shipTraits = []string{"怕生", "认真", "贪吃", "爱睡懒觉", "好胜", "天然", "稳重", "黏人"}
	shipLines  = []string{
		"「提督，早上好——啊，又睡过头了？」", "「这次演习，我会努力的！」", "「鱼雷，发射！」", "「提督，要吃间宫羊羹吗？」",
		"「唔……再睡五分钟。」", "「别小看我！」", "「报告！发现敌影！」", "「今天也请多关照。」",
	}

	gundamModels = []string{"RX-78-2", "ZGMF-X10A", "XXXG-00W0", "GN-001", "ASW-G-08", "MS-06S", "RX-0", "MSN-04"}
	gundamSeries = []string{
		"宇宙世纪", "未来世纪", "后殖民纪元", "正历", "灾后纪元", "一年战争", "格林普斯战役", "拉普拉斯之乱",
	}
	gundamWeapons = []string{
		"光束步枪", "光束军刀", "超级火箭炮", "浮游炮", "龙骑兵系统", "实体剑", "电热鞭", "六连装导弹",
	}
	gundamSystems = []string{
		"学习型电脑", "精神感应框架", "零式系统", "Trans-Am", "阿赖耶识", "EXAM系统", "NT-D", "生物传感器",
	}
	gundamAptitudes = []string{"S级", "A级", "B级", "新人类", "强化人", "调整者", "普通人", "未知"}

	spiritClasses = []string{
		"Saber", "Archer", "Lancer", "Rider", "Caster", "Assassin", "Berserker", "Ruler", "Avenger", "Alter Ego",
	}
	spiritNames = []string{
		"无名骑士", "星之射手", "苍蓝枪兵", "旅团长", "书页魔女", "影中刺客", "狂化战士", "裁定者",
	}
	spiritNoblePhantasms = []string{
		"终焉之星", "遥远理想的尽头", "贯穿苍穹之枪", "无名的凯旋", "万象之书", "无声的暗杀", "不灭的怒吼", "天平的裁决",
	}
	spiritAlignments = []string{"秩序·善", "中立·善", "混沌·善", "秩序·中庸", "中立·中庸", "混沌·中庸", "秩序·恶", "混沌·恶"}
	spiritParams     = []string{
		"筋力B 耐久A 敏捷C 魔力A 幸运E 宝具EX",
		"筋力A 耐久C 敏捷B 魔力B 幸运A 宝具A",
		"筋力C 耐久B 敏捷A 魔力C 幸运B 宝具B",
		"筋力E 耐久D 敏捷A+ 魔力A+ 幸运C 宝具EX",
	}

	moeActions = []string{"歪头", "眨眼", "鼓脸颊", "抱膝蹲", "原地转圈", "拽衣角", "举手", "捂住脸"}
	moeLines   = []string{
		"「诶嘿～」", "「才、才没有很可爱呢！」", "「你、你在看什么呀？」", "「哼，不理你了……才怪。」",
		"「今天也要摸摸头！」", "「呜哇，好害羞。」", "「可以再夸我一句吗？」", "「喵呜～」",
	}
	moeLevels    = []string{"30%", "55%", "80%", "95%", "120%", "200%", "10%", "66%"}
	moeReactions = []string{
		"围观群众纷纷捂住心脏", "有人当场宣布退休", "群里安静了三秒", "管理员默默点了赞",
		"有人开始截图", "猫都看呆了", "服务器负载短暂上升", "空气变甜了",
	}

	erogeRoles  = []string{"青梅竹马", "转学生", "学生会长", "图书委员", "咖啡店店员", "巫女", "大小姐", "后辈"}
	erogeRoutes = []string{"共通线", "个人线", "隐藏线", "友情线", "真结局", "坏结局", "日常线", "温泉线"}
	erogeLines  = []string{
		"「这可是秘密哦。」", "「明天，还在老地方见。」", "「我才不是特意为你……」", "「一起回家吧。」",
		"「这个，送给你。」", "「别告诉别人。」", "「……笨蛋。」", "「谢谢你。」",
	}
	erogeDifficulty = []string{"简单", "普通", "困难", "地狱", "看攻略", "靠运气", "未知", "锁好感度"}
)
