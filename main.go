// Package main ZeroBot-Plugin main file
package main

//go:generate go run github.com/FloatTech/ZeroBot-Plugin/abineundo/ref -r .

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	_ "net/http/pprof" // 供 -pprof 调试使用
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	_ "github.com/FloatTech/ZeroBot-Plugin/abineundo" // 设置插件优先级&更改控制台属性
	"github.com/FloatTech/ZeroBot-Plugin/kanban"      // 打印 banner

	// ---------以下插件均可通过前面加 // 注释，注释后停用并不加载插件--------- //
	// ----------------------插件优先级按顺序从高到低---------------------- //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	// ----------------------------高优先级区---------------------------- //
	// vvvvvvvvvvvvvvvvvvvvvvvvvvvv高优先级区vvvvvvvvvvvvvvvvvvvvvvvvvvvv //
	//               vvvvvvvvvvvvvv高优先级区vvvvvvvvvvvvvv               //
	//                      vvvvvvv高优先级区vvvvvvv                      //
	//                          vvvvvvvvvvvvvv                          //
	//                               vvvv                               //

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/antiabuse" // 违禁词

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/chat" // 基础词库

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/chatcount" // 聊天时长统计

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/sleepmanage" // 统计睡眠时间

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/airecord" // 群应用：AI声聊

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/atri" // ATRI词库

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/announce"    // 跨群 Markdown 公告（官机）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/imgreview"   // 出站图片内容审核（官机）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/joinreview"  // 进群审核（官机）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/manager"     // 群管
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/recall"      // 管理员撤回机器人消息（官机）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/servicemenu" // 服务菜单（列表/用法/主题/重载）

	officialbot "github.com/FloatTech/ZeroBot-Plugin/plugin/official/botmanager" // QQ官方机器人多账号管理

	_ "github.com/FloatTech/zbputils/job" // 定时指令触发器

	//                               ^^^^                               //
	//                          ^^^^^^^^^^^^^^                          //
	//                      ^^^^^^^高优先级区^^^^^^^                      //
	//               ^^^^^^^^^^^^^^高优先级区^^^^^^^^^^^^^^               //
	// ^^^^^^^^^^^^^^^^^^^^^^^^^^^^高优先级区^^^^^^^^^^^^^^^^^^^^^^^^^^^^ //
	// ----------------------------高优先级区---------------------------- //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	// ----------------------------中优先级区---------------------------- //
	// vvvvvvvvvvvvvvvvvvvvvvvvvvvv中优先级区vvvvvvvvvvvvvvvvvvvvvvvvvvvv //
	//               vvvvvvvvvvvvvv中优先级区vvvvvvvvvvvvvv               //
	//                      vvvvvvv中优先级区vvvvvvv                      //
	//                          vvvvvvvvvvvvvv                          //
	//                               vvvv                               //

	_ "github.com/FloatTech/ZeroBot-Plugin/custom"                   // 自定义插件合集
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/ahsai"             // ahsai tts
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aicover"           // AI翻唱（SVC Fusion）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aifalse"           // 服务器监控
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aiimage"           // AI画图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aiwife"            // 随机老婆
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/alipayvoice"       // 支付宝到账语音
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/animetrace"        // AnimeTrace 动画/Galgame识别
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/autowithdraw"      // 触发者撤回时也自动撤回
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/baiduaudit"        // 百度内容审核
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/base16384"         // base16384加解密
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/base64gua"         // base64卦加解密
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/baseamasiro"       // base天城文加解密
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/bilibili"          // b站相关
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/bilibiliparse"     // b站相关
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/bilibilipush"      // b站相关
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/bookreview"        // 哀伤雪刃吧推书记录
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/chess"             // 国际象棋
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/choose"            // 选择困难症帮手
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/chouxianghua"      // 说抽象话
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/chrev"             // 英文字符翻转
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/coser"             // 三次元小姐姐
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/cpstory"           // cp短打
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/crypter"           // 奇怪语言加解密
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/dailynews"         // 今日早报
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/danbooru"          // DeepDanbooru二次元图标签识别
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/diana"             // 嘉心糖发病
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/dish"              // 程序员做饭指南
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/drawlots"          // 多功能抽签
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/driftbottle"       // 漂流瓶
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/emojimix"          // 合成emoji
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/emozi"             // 颜文字抽象转写
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/event"             // 好友申请群聊邀请事件处理
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/font"              // 渲染任意文字到图片
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/fortune"           // 运势
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/funny"             // 笑话
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/genshin"           // 原神抽卡
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/gif"               // 制图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/github"            // 搜索GitHub仓库
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/grouppush"         // 指定群主动消息
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/guessmusic"        // 猜歌
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/handou"            // 猜成语
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/hitokoto"          // 一言
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/hs"                // 炉石
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/hyaku"             // 百人一首
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/inject"            // 注入指令
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/jandan"            // 煎蛋网无聊图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/jptingroom"        // 日语听力学习材料
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/kfccrazythursday"  // 疯狂星期四
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/llm"               // 大模型聊天和群聊总结
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/lolicon"           // lolicon 随机图片
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/lolimi"            // 桑帛云 API
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/magicprompt"       // magicprompt吟唱提示
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/mcfish"            // 钓鱼模拟器
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/memepack"          // 表情包收藏
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/midicreate"        // 简易midi音乐制作
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/minecraftobserver" // Minecraft服务器监控&订阅
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/movies"            // 电影插件
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/moyu"              // 摸鱼
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/moyucalendar"      // 摸鱼人日历
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/music"             // 点歌
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/nativesetu"        // 本地涩图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/nbnhhsh"           // 拼音首字母缩写释义工具
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/nihongo"           // 日语语法学习
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/niuniu"            // 牛牛大作战
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/novel"             // 铅笔小说网搜索
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/nsfw"              // nsfw图片识别
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/nwife"             // 本地老婆
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/omikuji"           // 浅草寺求签
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/pig"               // 来份猪猪
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/poker"             // 抽扑克
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/qqwife"            // 一群一天一夫一妻制群老婆
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/qzone"             // qq空间表白墙
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/realcugan"         // realcugan清晰术
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/reborn"            // 投胎
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/robbery"           // 打劫群友的ATRI币
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/rsshub"            // RSSHub订阅姬
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/runcode"           // 在线运行代码
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/saucenao"          // 以图搜图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/score"             // 分数
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/setutime"          // 来份涩图
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/shadiao"           // 沙雕app
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/shindan"           // 测定
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/socmark"           // 手机性能排行（SoC/手机/显卡天梯与对比）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/splayer"           // SPlayer-Next 播放器控制
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/steam"             // steam相关
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/tarot"             // 抽塔罗牌
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/tiangou"           // 舔狗日记
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/tracemoe"          // 搜番
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/translation"       // 翻译
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/tts"               // TTS语音合成（GPT-SoVITS）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/tuba"              // 图吧助手（配件比价/涨跌/装机）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wallet"            // 钱包
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wantquotes"        // 据意查句
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/warframeapi"       // warframeAPI插件
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wife"              // 抽老婆
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wordcloud"         // 词云图（默认关闭，管理员「开启词云」启用）
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wordcount"         // 聊天热词
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/wordle"            // 猜单词
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/xhstext"           // 小红书文案
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/ygocdb"            // 游戏王白鸽API卡查
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/ygotrade"          // 游戏王集换社卡价查询
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/ymgal"             // 月幕galgame
	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/yujn"              // 遇见API

	// _ "github.com/FloatTech/ZeroBot-Plugin/plugin/wtf"           // 鬼东西

	//                               ^^^^                               //
	//                          ^^^^^^^^^^^^^^                          //
	//                      ^^^^^^^中优先级区^^^^^^^                      //
	//               ^^^^^^^^^^^^^^中优先级区^^^^^^^^^^^^^^               //
	// ^^^^^^^^^^^^^^^^^^^^^^^^^^^^中优先级区^^^^^^^^^^^^^^^^^^^^^^^^^^^^ //
	// ----------------------------中优先级区---------------------------- //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	// ----------------------------低优先级区---------------------------- //
	// vvvvvvvvvvvvvvvvvvvvvvvvvvvv低优先级区vvvvvvvvvvvvvvvvvvvvvvvvvvvv //
	//               vvvvvvvvvvvvvv低优先级区vvvvvvvvvvvvvv               //
	//                      vvvvvvv低优先级区vvvvvvv                      //
	//                          vvvvvvvvvvvvvv                          //
	//                               vvvv                               //

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aichatcfg" // AI聊天配置

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/aichat" // AI聊天

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/curse" // 骂人

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/thesaurus" // 词典匹配回复

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/lexicon" // 多引擎词库（txt 脚本词库应答）

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/breakrepeat" // 打断复读

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/linkparse" // 聚合解析(抖音/快手/网易云)

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/adminapi" // 管理API(安卓管理客户端后台)

	_ "github.com/FloatTech/ZeroBot-Plugin/plugin/ownerverify" // 主人验证(控制台验证码添加超级用户)

	//                               ^^^^                               //
	//                          ^^^^^^^^^^^^^^                          //
	//                      ^^^^^^^低优先级区^^^^^^^                      //
	//               ^^^^^^^^^^^^^^低优先级区^^^^^^^^^^^^^^               //
	// ^^^^^^^^^^^^^^^^^^^^^^^^^^^^低优先级区^^^^^^^^^^^^^^^^^^^^^^^^^^^^ //
	// ----------------------------低优先级区---------------------------- //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	//                                                                  //
	// -----------------------以下为内置依赖，勿动------------------------ //
	"github.com/FloatTech/floatbox/file"
	"github.com/FloatTech/floatbox/process"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/driver"
	"github.com/wdvxdr1123/ZeroBot/message"

	// webctrl "github.com/FloatTech/zbputils/control/web"

	"github.com/FloatTech/ZeroBot-Plugin/driver/selector"
	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
	// -----------------------以上为内置依赖，勿动------------------------ //
)

// zbpcfg 是 config.json 的结构，定义在 driver/selector 中，
// 通过 mode 字段在 qq(个人QQ/OneBot) 与 qbot(QQ官方机器人) 之间切换。
type zbpcfg = selector.Config

var config zbpcfg

func init() {
	sus := make([]int64, 0, 16)
	// 解析命令行参数
	d := flag.Bool("d", false, "Enable debug level log and higher.")
	w := flag.Bool("w", false, "Enable warning level log and higher.")
	h := flag.Bool("h", false, "Display this help.")
	// g := flag.String("g", "127.0.0.1:3000", "Set webui url.")
	// 直接写死 AccessToken 时，请更改下面第二个参数
	token := flag.String("t", "", "Set AccessToken of WSClient.")
	// 直接写死 URL 时，请更改下面第二个参数
	url := flag.String("u", "ws://192.168.1.244:6700", "Set Url of WSClient.")
	// 默认昵称
	adana := flag.String("n", "亚托莉", "Set default nickname.")
	prefix := flag.String("p", "/", "Set command prefix.")
	runcfg := flag.String("c", "", "Run from config file.")
	save := flag.String("s", "", "Save default config to file and exit.")
	late := flag.Uint("l", 233, "Response latency (ms).")
	rsz := flag.Uint("r", 4096, "Receiving buffer ring size.")
	maxpt := flag.Uint("x", 4, "Max process time (min).")
	markmsg := flag.Bool("m", false, "Don't mark message as read automatically")
	fb64 := flag.Bool("fb64", false, "Force to send base64 file.")
	flag.BoolVar(&file.SkipOriginal, "mirror", false, "Use mirrored lazy data at first")
	pprofAddr := flag.String("pprof", "", "Enable pprof server at this address (e.g. 127.0.0.1:6060), off if empty")

	flag.Parse()

	if *pprofAddr != "" {
		go func() {
			logrus.Println("[pprof] listening on", *pprofAddr)
			_ = http.ListenAndServe(*pprofAddr, nil)
		}()
	}

	if *h {
		fmt.Println("Usage:")
		flag.PrintDefaults()
		os.Exit(0)
	}
	if *d && !*w {
		logrus.SetLevel(logrus.DebugLevel)
	}
	if *w {
		logrus.SetLevel(logrus.WarnLevel)
	}

	for _, s := range flag.Args() {
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			continue
		}
		sus = append(sus, i)
	}

	// 通过代码写死的方式添加主人账号
	// sus = append(sus, 2062271425)
	// sus = append(sus, 2017028739)

	// 从 data/superusers.txt 读取超级用户 QQ，每行一个，支持 # 注释
	if f, err := os.Open("data/superusers.txt"); err == nil {
		data, err := io.ReadAll(f)
		f.Close()
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
				if i, err := strconv.ParseInt(line, 10, 64); err == nil {
					sus = append(sus, i)
				}
			}
		}
	} else {
		logrus.Infoln("[main] 未找到 data/superusers.txt, 请创建并写入你的QQ号以启用管理命令")
	}

	// 启用 webui
	// go webctrl.RunGui(*g)

	// 先按命令行参数构造默认配置（qq 模式）
	config.Mode = "qq"
	config.W = []*driver.WSClient{driver.NewWebSocketClient(*url, *token)}
	config.Z = zero.Config{
		NickName:       append([]string{*adana}, "ATRI", "atri", "亚托莉", "アトリ"),
		CommandPrefix:  *prefix,
		SuperUsers:     sus,
		RingLen:        *rsz,
		Latency:        time.Duration(*late) * time.Millisecond,
		MaxProcessTime: time.Duration(*maxpt) * time.Minute,
		MarkMessage:    !*markmsg,
	}
	config.ForceBase64File = *fb64
	if err := config.Build(); err != nil {
		panic(err)
	}

	if *save != "" {
		f, err := os.Create(*save)
		if err != nil {
			panic(err)
		}
		err = json.NewEncoder(f).Encode(&config)
		f.Close()
		if err != nil {
			panic(err)
		}
		logrus.Infoln("[main] 配置文件已保存到", *save)
		os.Exit(0)
	}

	// 支持通过 config.json 的 mode 字段切换通信方式：
	// 未指定 -c 时自动读取当前目录的 config.json。
	cfgPath := *runcfg
	if cfgPath == "" {
		if st, err := os.Stat("config.json"); err == nil && !st.IsDir() {
			cfgPath = "config.json"
			logrus.Infoln("[main] 未指定 -c, 自动读取当前目录 config.json")
		}
	}
	if cfgPath == "" {
		logrus.Infoln("[main] 未找到配置文件, 使用命令行参数启动 qq(个人QQ/OneBot) 模式")
		return
	}

	// 支持 JSONC：允许 // 与 /* */ 注释，避免手改配置时因注释导致启动崩溃。
	loaded, err := selector.Load(cfgPath)
	if err != nil {
		panic(fmt.Errorf("读取配置文件 %s 失败: %w", cfgPath, err))
	}
	config = *loaded
	if len(config.Z.NickName) == 0 {
		config.Z.NickName = append([]string{*adana}, "ATRI", "atri", "亚托莉", "アトリ")
	}
	if config.Z.CommandPrefix == "" {
		config.Z.CommandPrefix = *prefix
	}
	if err := config.Build(); err != nil {
		panic(fmt.Errorf("配置文件 %s 构建驱动失败: %w", cfgPath, err))
	}
	// data/superusers.txt 与命令行参数作为额外超级用户，避免切换配置后丢失管理员。
	config.Z.SuperUsers = selector.MergeIDs(config.Z.SuperUsers, sus...)
	mode := config.Mode
	if mode == "qbot" {
		logrus.Infoln("[main] 从", cfgPath, "读取配置文件, 运行模式: qbot(QQ官方机器人)")
		logrus.Infoln("[main] 已启用 QQ 官方机器人驱动, app_id:", config.Official.AppID)
	} else {
		logrus.Infoln("[main] 从", cfgPath, "读取配置文件, 运行模式: qq(个人QQ/OneBot)")
	}
}

func main() {
	if !strings.Contains(runtime.Version(), "go1.2") { // go1.20之前版本需要全局 seed，其他插件无需再 seed
		rand.Seed(time.Now().UnixNano()) //nolint: staticcheck
	}
	message.SetForceBase64File(config.ForceBase64File)

	// 跳过 github 原始资源站, 直接用镜像, 避免启动时每个文件等 1 分钟超时
	file.SkipOriginal = true

	// 修复 ZeroBot CommandRule 在 @机器人 + 命令 场景下的匹配 bug：
	// CommandRule 只检查 Message[0].Type == "text"，
	// 但 @机器人 时 Message[0] 是 "at" 段，Message[1] 才是 text，
	// 导致所有 /全局沉默 /启用 等命令永远匹配不上。
	// 在 FirstPriority(0) 把 text 段提到最前面，让 CommandRule 正常工作。
	zero.OnMessage(func(ctx *zero.Ctx) bool {
		if len(ctx.Event.Message) < 2 {
			return false
		}
		if ctx.Event.Message[0].Type == "text" {
			return false
		}
		textIdx := -1
		for i, seg := range ctx.Event.Message {
			if seg.Type == "text" {
				textIdx = i
				break
			}
		}
		if textIdx <= 0 {
			return false
		}
		text := strings.TrimLeft(ctx.Event.Message[textIdx].Data["text"], " ")
		if !strings.HasPrefix(text, zero.BotConfig.CommandPrefix) {
			return false
		}
		// 把第一个 text 段移到最前面
		segs := make(message.Message, 0, len(ctx.Event.Message))
		segs = append(segs, ctx.Event.Message[textIdx])
		segs = append(segs, ctx.Event.Message[:textIdx]...)
		segs = append(segs, ctx.Event.Message[textIdx+1:]...)
		ctx.Event.Message = segs
		return false // 不拦截，让后续 matcher 继续匹配
	}).FirstPriority().Handle(func(_ *zero.Ctx) {})

	// 帮助
	zero.OnFullMatchGroup([]string{"help", "/help", ".help", "菜单"}, zero.OnlyToMe).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			ctx.SendChain(message.Text(banner.Banner, "\n管理发送\"/服务列表\"查看 bot 功能\n发送\"/用法name\"查看功能用法"))
		})
	zero.OnFullMatch("查看zbp公告", zero.OnlyToMe, zero.AdminPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			ctx.SendChain(message.Text(strings.ReplaceAll(kanban.Kanban(), "\t", "")))
		})
	// 加载 data/<官机QQ号>/official_bot.json 中的官方机器人，追加为额外的通信驱动
	officialbot.LoadAll(&config.Z)

	zero.RunAndBlock(&config.Z, process.GlobalInitMutex.Unlock)
}
