package aipainting

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/AnimeAPI/wallet"
)

var (
	en    *control.Engine
	st    *store
	gpuMu sync.Mutex
)

func init() {
	en = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "AI 绘图（Stable Diffusion / Zerobot API）",
		Help:              helpText,
		PrivateDataFolder: "aipainting",
	})
	st = newStore(en.DataFolder())
	registerHandlers()
}

func registerHandlers() {
	// 绘图
	en.OnPrefixGroup([]string{"#绘图", "#咏唱", "#绘画"}).SetBlock(true).Handle(drawHandler)
	en.OnCommandGroup([]string{"绘图", "咏唱", "绘画"}).SetBlock(true).Handle(drawHandler)

	// 再来一张
	en.OnFullMatchGroup([]string{"#再来一张", "#再画一张", "#继续画"}).SetBlock(true).Handle(againHandler)
	en.OnCommandGroup([]string{"再来一张", "再画一张"}).SetBlock(true).Handle(againHandler)

	// 图生图
	en.OnPrefixGroup([]string{"#重绘", "#图生图"}).SetBlock(true).Handle(redrawHandler)
	en.OnCommandGroup([]string{"重绘", "图生图"}).SetBlock(true).Handle(redrawHandler)

	// 二次元的我
	en.OnFullMatchGroup([]string{"#二次元的我", "/二次元的我", "／二次元的我"}).SetBlock(true).Handle(animeMeHandler)

	// 图片工具
	en.OnFullMatchGroup([]string{"#鉴赏", "#反推"}).SetBlock(true).Handle(interrogateHandler)
	en.OnCommandGroup([]string{"鉴赏", "反推"}).SetBlock(true).Handle(interrogateHandler)
	en.OnPrefixGroup([]string{"#大清晰术", "#高清化", "/大清晰术", "／大清晰术", "/高清化", "／高清化"}).SetBlock(true).Handle(upscaleHandler)

	// 翻译
	en.OnPrefixGroup([]string{"#ap翻译", "#翻译提示词", "/ap翻译", "／ap翻译", "/翻译提示词", "／翻译提示词"}).SetBlock(true).Handle(translateHandler)

	// 帮助与状态
	en.OnFullMatchGroup([]string{"#ap帮助", "#ap说明书", "#绘图帮助"}).SetBlock(true).Handle(helpHandler)
	en.OnCommandGroup([]string{"ap帮助", "绘图帮助"}).SetBlock(true).Handle(helpHandler)
	en.OnFullMatch("#ap状态").SetBlock(true).Handle(statusHandler)
	en.OnCommand("ap状态").SetBlock(true).Handle(statusHandler)

	// 模型 / VAE / Lora / 采样器
	en.OnPrefix("#模型列表").SetBlock(true).Handle(modelListHandler)
	en.OnPrefix("#切换模型").SetBlock(true).Handle(switchModelHandler)
	en.OnPrefix("#VAE列表").SetBlock(true).Handle(vaeListHandler)
	en.OnPrefix("#vae列表").SetBlock(true).Handle(vaeListHandler)
	en.OnPrefix("#切换VAE").SetBlock(true).Handle(switchVAEHandler)
	en.OnPrefix("#切换vae").SetBlock(true).Handle(switchVAEHandler)
	en.OnPrefix("#Lora列表").SetBlock(true).Handle(loraListHandler)
	en.OnPrefix("#lora列表").SetBlock(true).Handle(loraListHandler)
	en.OnFullMatchGroup([]string{"#采样器列表", "#采样方法列表"}).SetBlock(true).Handle(samplerListHandler)

	// 个人默认参数
	en.OnPrefix("#ap设置默认").SetBlock(true).Handle(setDefaultHandler)
	en.OnFullMatchGroup([]string{"#ap查看默认参数", "#ap查看参数"}).SetBlock(true).Handle(viewDefaultHandler)
	en.OnFullMatch("#ap重置默认参数").SetBlock(true).Handle(resetDefaultHandler)

	// 预设
	en.OnFullMatch("#ap预设列表").SetBlock(true).Handle(listPresetsHandler)
	en.OnPrefix("#ap添加预设").SetBlock(true).Handle(addPresetHandler)
	en.OnPrefix("#ap删除预设").SetBlock(true).Handle(deletePresetHandler)
	en.OnPrefix("#ap使用预设").SetBlock(true).Handle(usePresetHandler)

	// 管理员
	en.OnPrefix("#ap设置全局", zero.SuperUserPermission).SetBlock(true).Handle(setGlobalHandler)
	en.OnFullMatch("#ap查看全局参数", zero.SuperUserPermission).SetBlock(true).Handle(viewGlobalHandler)
}

// ---------- 通用工具 ----------

func argsOf(ctx *zero.Ctx) string {
	if v, ok := ctx.State["args"]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// chargeCoins 扣除一次图片操作的金币；余额不足时提示并返回 false。
func chargeCoins(ctx *zero.Ctx, cost int, action string) bool {
	if cost <= 0 || ctx.Event.UserID == 0 {
		return true
	}
	uid := ctx.Event.UserID
	have := wallet.GetWalletOf(uid)
	if have < cost {
		send(ctx, fmt.Sprintf("💰 %s需要 %d %s，你当前只有 %d %s\n发送「签到」可以获取%s",
			action, cost, wallet.GetWalletName(), have, wallet.GetWalletName(), wallet.GetWalletName()))
		return false
	}
	if err := wallet.InsertWalletOf(uid, -cost); err != nil {
		send(ctx, "💰 扣费失败："+err.Error())
		return false
	}
	return true
}

// refundCoins 退回操作失败的金币。
func refundCoins(ctx *zero.Ctx, cost int) {
	if cost > 0 && ctx.Event.UserID != 0 {
		_ = wallet.InsertWalletOf(ctx.Event.UserID, cost)
	}
}

func send(ctx *zero.Ctx, text string) {
	ctx.SendChain(message.Text(text))
}

func failText(prefix string, err error) string {
	if err == nil {
		return prefix
	}
	return prefix + "：" + err.Error()
}

// ---------- 绘图 ----------

func drawHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	if text == "" {
		send(ctx, "用法：#绘图 提示词 [横图|竖图|方图] [步数N] [2张] [采样器]\n发送 #ap帮助 查看完整说明")
		return
	}
	cfg := st.Config()
	job, _ := buildJob(text, cfg, st.Settings(ctx.Event.UserID))
	if job.Prompt == "" {
		send(ctx, "提示词是空的，试试：#绘图 1girl, 白裙, 樱花")
		return
	}
	executeJob(ctx, job)
}

func againHandler(ctx *zero.Ctx) {
	uid := ctx.Event.UserID
	last, ok := st.Last(uid)
	if !ok {
		send(ctx, "还没有画过图，先用 #绘图 画一张吧")
		return
	}
	if last.Image {
		send(ctx, "上一条是图生图，请重新发图并使用 #重绘")
		return
	}
	job := drawJob{
		Prompt:      last.Prompt,
		Negative:    last.Negative,
		Width:       last.Width,
		Height:      last.Height,
		Orientation: last.Orientation,
		Steps:       last.Steps,
		CFG:         last.CFG,
		Sampler:     last.Sampler,
		Seed:        -1,
		Count:       1,
		Denoise:     last.Denoise,
		Mode:        "txt2img",
	}
	executeJob(ctx, job)
}

func redrawHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	cfg := st.Config()
	us := st.Settings(ctx.Event.UserID)
	job, _ := buildJob(text, cfg, us)
	if job.Prompt == "" {
		job.Prompt = "anime style, masterpiece, best quality, detailed"
	}
	data, err := inputImage(ctx)
	if err != nil {
		send(ctx, failText("没拿到图片", err)+"\n请在发送 #重绘 时附带图片，或回复一张图片")
		return
	}
	job.ImageB64 = encodeImage(data)
	job.Mode = "img2img"
	job.Count = 1
	executeJob(ctx, job)
}

func animeMeHandler(ctx *zero.Ctx) {
	cfg := st.Config()
	us := st.Settings(ctx.Event.UserID)
	text := argsOf(ctx)
	job, _ := buildJob(text, cfg, us)
	if job.Prompt == "" {
		job.Prompt = "anime style portrait, masterpiece, best quality, detailed face"
	}
	data, err := avatarImage(ctx)
	if err != nil {
		send(ctx, failText("头像下载失败", err)+"\n可以发一张图，然后用 #重绘 试试")
		return
	}
	job.ImageB64 = encodeImage(data)
	job.Mode = "img2img"
	job.Denoise = 0.5
	job.Count = 1
	executeJob(ctx, job)
}

func executeJob(ctx *zero.Ctx, job drawJob) {
	cfg := st.Config()
	uid := ctx.Event.UserID
	gid := ctx.Event.GroupID

	if ok, reason := st.AllowDraw(uid, cfg); !ok {
		send(ctx, "⏳ "+reason)
		return
	}
	if !gpuMu.TryLock() {
		send(ctx, "GPU 正在忙，等前面的人画完再试~")
		return
	}
	defer gpuMu.Unlock()

	// 绘图类操作先扣金币，失败自动退回
	cost := cfg.CoinDraw
	if !chargeCoins(ctx, cost, "绘图") {
		return
	}
	paid := false
	defer func() {
		if !paid {
			refundCoins(ctx, cost)
		}
	}()

	// 输入图先过一遍违规检测：别拿违规图去重绘/二次元化
	if job.ImageB64 != "" && cfg.NSFWCheck && cfg.NSFWCheckInput {
		if resp, safe := checkImageSafety(job.ImageB64, cfg); !safe {
			send(ctx, "🛡 这张图被判定为违规（rating="+ratingText(resp)+"），换一张再试吧")
			return
		}
	}

	mode := "txt2img"
	action := "少女绘制中"
	if job.ImageB64 != "" {
		mode = "img2img"
		action = "少女重绘中"
	}
	send(ctx, "🎨 "+action+"...（6G 显存首次加载模型会比较慢）")

	seed := job.Seed
	var images []string
	var last drawResponse
	var firstErr error
	start := time.Now()
	succeeded := 0
	for i := 0; i < job.Count; i++ {
		payload := drawPayload{
			Prompt:         job.Prompt,
			NegativePrompt: job.Negative,
			Image:          job.ImageB64,
			Width:          job.Width,
			Height:         job.Height,
			Orientation:    job.Orientation,
			Steps:          job.Steps,
			CFGScale:       job.CFG,
			Seed:           seed,
			Sampler:        job.Sampler,
			Translate:      cfg.Translate,
			UserID:         uid,
			GroupID:        gid,
		}
		if mode == "img2img" {
			payload.DenoisingStrength = job.Denoise
		}
		if job.HiresScale > 1 {
			payload.Hires = &hiresPayload{Enabled: true, Scale: job.HiresScale}
		}
		// 生成后超分：比高清修复快得多，也不用二次扩散
		if cfg.UpscaleAfter > 1 {
			payload.UpscaleAfter = cfg.UpscaleAfter
			payload.UpscaleModel = cfg.UpscaleModel
		}
		resp, err := apiDraw(payload)
		if err != nil {
			firstErr = err
			break
		}
		if len(resp.Images) == 0 {
			firstErr = fmt.Errorf("服务端没有返回图片")
			break
		}
		last = resp
		images = append(images, resp.Images...)
		succeeded++
		if seed >= 0 {
			seed++
		}
	}

	if len(images) == 0 {
		send(ctx, failText("❌ 绘制失败", firstErr))
		return
	}

	// 发送前逐张做违规检测：QQ 对露点/擦边图封号很狠，违规图直接丢弃不发
	blockedCount := 0
	var blockedRatings []string
	if cfg.NSFWCheck {
		kept := make([]string, 0, len(images))
		for _, img := range images {
			resp, safe := checkImageSafety(img, cfg)
			if !safe {
				blockedCount++
				blockedRatings = append(blockedRatings, ratingText(resp))
				continue
			}
			kept = append(kept, img)
		}
		images = kept
		if len(images) == 0 {
			st.Remember(uid, lastDraw{
				Prompt:      job.Prompt,
				Negative:    job.Negative,
				Width:       job.Width,
				Height:      job.Height,
				Orientation: job.Orientation,
				Steps:       job.Steps,
				CFG:         job.CFG,
				Sampler:     job.Sampler,
				Denoise:     job.Denoise,
				Seed:        last.Seed,
				Image:       mode == "img2img",
			})
			send(ctx, fmt.Sprintf("🛡 生成结果被安全策略拦截（rating=%s），已丢弃，没有发出来。\n换个提示词再试吧~",
				strings.Join(blockedRatings, "/")))
			return
		}
	}

	if paths := saveImages(images, last.Seed); len(paths) > 0 {
		send(ctx, "已保存到本地："+paths[0])
	}

	summary := buildSummary(job, last, mode, time.Since(start), succeeded)
	st.Remember(uid, lastDraw{
		Prompt:      job.Prompt,
		Negative:    job.Negative,
		Width:       job.Width,
		Height:      job.Height,
		Orientation: job.Orientation,
		Steps:       job.Steps,
		CFG:         job.CFG,
		Sampler:     job.Sampler,
		Denoise:     job.Denoise,
		Seed:        last.Seed,
		Image:       mode == "img2img",
	})
	if blockedCount > 0 {
		summary += fmt.Sprintf("\n🛡 安全过滤：已丢弃 %d 张违规图（rating=%s）",
			blockedCount, strings.Join(blockedRatings, "/"))
	}
	if firstErr != nil {
		summary += "\n⚠️ 中途中断：" + firstErr.Error()
	}
	paid = true
	sendImages(ctx, images, summary)
}

func buildSummary(job drawJob, resp drawResponse, mode string, elapsed time.Duration, count int) string {
	var sb strings.Builder
	sb.WriteString("✅ 绘制完成")
	if count > 1 {
		sb.WriteString(fmt.Sprintf("（%d 张）", count))
	}
	sb.WriteString(fmt.Sprintf(" | %.1fs", elapsed.Seconds()))
	sb.WriteString(" | " + formatSize(job, resp))
	if resp.Steps > 0 {
		sb.WriteString(fmt.Sprintf(" | %d 步", resp.Steps))
	}
	if resp.CFGScale > 0 {
		sb.WriteString(fmt.Sprintf(" | CFG %g", resp.CFGScale))
	}
	if resp.Sampler != "" {
		sb.WriteString(" | " + resp.Sampler)
	}
	if resp.Seed > 0 {
		sb.WriteString(fmt.Sprintf(" | 种子 %d", resp.Seed))
	}
	if mode == "img2img" {
		sb.WriteString(fmt.Sprintf(" | 重绘 %g", job.Denoise))
	}
	if job.HiresScale > 1 {
		sb.WriteString(fmt.Sprintf(" | Hires %gx", job.HiresScale))
	} else if resp.UpscaleAfter > 1 {
		sb.WriteString(fmt.Sprintf(" | 超分 %gx", resp.UpscaleAfter))
	}
	if resp.Model != "" {
		sb.WriteString("\n模型：" + resp.Model)
	}
	if resp.Translate != "" && resp.Translate != "none" {
		sb.WriteString(" | 提示词翻译：" + resp.Translate)
	}
	if len(resp.Warnings) > 0 {
		warn := strings.Join(resp.Warnings, "；")
		if len(warn) > 160 {
			warn = warn[:160] + "..."
		}
		sb.WriteString("\n⚠️ " + warn)
	}
	return sb.String()
}

// ---------- 图片工具 ----------

func interrogateHandler(ctx *zero.Ctx) {
	data, err := inputImage(ctx)
	if err != nil {
		send(ctx, failText("没拿到图片", err))
		return
	}
	if !gpuMu.TryLock() {
		send(ctx, "GPU 正在忙，稍后再试~")
		return
	}
	defer gpuMu.Unlock()

	cost := st.Config().CoinInterrogate
	if !chargeCoins(ctx, cost, "鉴赏") {
		return
	}
	paid := false
	defer func() {
		if !paid {
			refundCoins(ctx, cost)
		}
	}()

	send(ctx, "🔍 正在识别图片标签...")
	resp, err := apiInterrogate(encodeImage(data), 0.35)
	if err != nil {
		send(ctx, failText("❌ 鉴赏失败", err)+"\n如果提示模型不存在，请先在 WebUI 的 Tagger 扩展里下载 WD14 模型")
		return
	}
	tags := resp.Tags
	if len(tags) > 40 {
		tags = tags[:40]
	}
	var sb strings.Builder
	sb.WriteString("🔍 识别结果（" + resp.Model + "）\n")
	if len(tags) == 0 {
		sb.WriteString("（没有识别到标签）\n")
	} else {
		sb.WriteString(strings.Join(tags, ", "))
		sb.WriteString("\n")
	}
	if resp.Rating != "" {
		sb.WriteString("评级：" + resp.Rating)
		if resp.NSFW {
			sb.WriteString("（NSFW）")
		}
	}
	if resp.Warning != "" {
		sb.WriteString("\n⚠️ " + resp.Warning)
	}
	paid = true
	send(ctx, sb.String())
}

func upscaleHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	scale := 2.0
	if text != "" {
		if v, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil {
			scale = v
		}
	}
	if scale < 1 {
		scale = 2
	}
	if scale > 2 {
		scale = 2
	}
	data, err := inputImage(ctx)
	if err != nil {
		send(ctx, failText("没拿到图片", err))
		return
	}
	if !gpuMu.TryLock() {
		send(ctx, "GPU 正在忙，稍后再试~")
		return
	}
	defer gpuMu.Unlock()

	cfg := st.Config()
	cost := cfg.CoinUpscale
	if !chargeCoins(ctx, cost, "放大") {
		return
	}
	paid := false
	defer func() {
		if !paid {
			refundCoins(ctx, cost)
		}
	}()

	input := encodeImage(data)
	if cfg.NSFWCheck && cfg.NSFWCheckInput {
		if resp, safe := checkImageSafety(input, cfg); !safe {
			send(ctx, "🛡 这张图被判定为违规（rating="+ratingText(resp)+"），换一张再试吧")
			return
		}
	}

	send(ctx, fmt.Sprintf("🔎 正在放大 %g 倍...", scale))
	resp, err := apiUpscale(input, scale, "")
	if err != nil {
		send(ctx, failText("❌ 放大失败", err))
		return
	}
	if resp.Image == "" {
		send(ctx, "❌ 放大失败：服务端没有返回图片")
		return
	}
	if cfg.NSFWCheck {
		if check, safe := checkImageSafety(resp.Image, cfg); !safe {
			send(ctx, "🛡 放大结果被安全策略拦截（rating="+ratingText(check)+"），没有发出来。")
			return
		}
	}
	paid = true
	sendImages(ctx, []string{resp.Image}, fmt.Sprintf("✅ 放大完成（%s %gx）", resp.Upscaler, resp.Scale))
}

func translateHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	if text == "" {
		send(ctx, "用法：#ap翻译 中文提示词")
		return
	}
	resp, err := apiTranslate(text)
	if err != nil {
		send(ctx, failText("❌ 翻译失败", err))
		return
	}
	send(ctx, fmt.Sprintf("原文：%s\n英文：%s\n方式：%s", text, resp.Text, resp.Method))
}

// ---------- 状态 / 帮助 ----------

func helpHandler(ctx *zero.Ctx) {
	send(ctx, helpText)
}

func statusHandler(ctx *zero.Ctx) {
	cfg := st.Config()
	resp, err := apiStatus()
	if err != nil {
		send(ctx, failText("❌ 连不上绘图 API（"+cfg.APIBase+"）", err)+"\n请确认 WebUI 已经用 start-webui-api.bat 启动")
		return
	}
	var sb strings.Builder
	sb.WriteString("🧠 Zerobot 绘图后端\n")
	sb.WriteString("API：" + cfg.APIBase + "\n")
	if resp.Model != "" {
		sb.WriteString("模型：" + resp.Model + "（" + resp.ModelFamily + "）\n")
	}
	if resp.GPU.Available {
		sb.WriteString(fmt.Sprintf("显卡：%s（%.1f/%.1f GB 空闲）\n",
			resp.GPU.Name,
			float64(resp.GPU.FreeVRAM)/1024/1024/1024,
			float64(resp.GPU.TotalVRAM)/1024/1024/1024))
	} else {
		sb.WriteString("显卡：不可用（CPU 模式会很慢）\n")
	}
	sb.WriteString(fmt.Sprintf("上限：%dx%d 像素、%d 步\n", resp.Limits.MaxSide, resp.Limits.MaxSide, resp.Limits.MaxSteps))
	if resp.Recommended.Steps > 0 {
		sb.WriteString(fmt.Sprintf("推荐：%v（竖图）、%d 步\n", resp.Recommended.Portrait, resp.Recommended.Steps))
	}
	if resp.QueueBusy {
		sb.WriteString("队列：正在绘图\n")
	} else {
		sb.WriteString("队列：空闲\n")
	}
	sb.WriteString(fmt.Sprintf("冷却：%d 秒 | 每日上限：%d", cfg.CooldownSeconds, cfg.DailyLimit))
	if cfg.UpscaleAfter > 1 {
		sb.WriteString(fmt.Sprintf("\n✨ 出图后超分：%gx（%s）", cfg.UpscaleAfter, cfg.UpscaleModel))
	}
	if cfg.NSFWCheck {
		sb.WriteString("\n🛡 违规检测：开（拦截 " + strings.Join(cfg.NSFWBlockRatings, "/") + "）")
		if cfg.NSFWCheckInput {
			sb.WriteString("，输入图也检查")
		}
	} else {
		sb.WriteString("\n⚠️ 违规检测：关（发擦边图有封号风险）")
	}
	send(ctx, sb.String())
}

// ---------- 模型 ----------

func modelListHandler(ctx *zero.Ctx) {
	page := 1
	if v := argsOf(ctx); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	resp, err := apiModels()
	if err != nil {
		send(ctx, failText("❌ 获取模型列表失败", err))
		return
	}
	const perPage = 15
	models := resp.Models
	total := len(models)
	maxPage := (total + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	if page > maxPage {
		page = maxPage
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🎨 模型列表（%d 个，第 %d/%d 页）\n", total, page, maxPage))
	startIdx := (page - 1) * perPage
	for i := startIdx; i < startIdx+perPage && i < total; i++ {
		name := models[i].ModelName
		if name == "" {
			name = models[i].Title
		}
		if len(name) > 48 {
			name = name[:48] + "..."
		}
		mark := " "
		if strings.Contains(resp.Current, name) {
			mark = "★"
		}
		if looksSDXL(name) {
			name += "  [SDXL·6G卡很慢]"
		}
		sb.WriteString(fmt.Sprintf("%s%d. %s\n", mark, i+1, name))
	}
	sb.WriteString("用 #切换模型 序号 或 关键词 切换")
	send(ctx, sb.String())
}

func switchModelHandler(ctx *zero.Ctx) {
	arg := argsOf(ctx)
	if arg == "" {
		send(ctx, "用法：#切换模型 序号 或 关键词\n先用 #模型列表 查看")
		return
	}
	target := arg
	if idx, err := strconv.Atoi(arg); err == nil {
		resp, err := apiModels()
		if err != nil {
			send(ctx, failText("❌ 获取模型列表失败", err))
			return
		}
		if idx < 1 || idx > len(resp.Models) {
			send(ctx, fmt.Sprintf("序号超出范围（1-%d）", len(resp.Models)))
			return
		}
		target = resp.Models[idx-1].ModelName
	}
	send(ctx, "🔄 正在切换模型，6G 显存下可能需要几分钟...")
	resp, err := apiSwitchModel(target)
	if err != nil {
		send(ctx, failText("❌ 切换模型失败", err))
		return
	}
	send(ctx, "✅ 当前模型："+resp.Model)
	if looksSDXL(resp.Model) {
		send(ctx, "⚠️ 这是 SDXL 模型：6G 显存 + fp32 下单张要等很久，建议用 SD1.5 模型")
	}
}

func vaeListHandler(ctx *zero.Ctx) {
	resp, err := apiVAEs()
	if err != nil {
		send(ctx, failText("❌ 获取 VAE 列表失败", err))
		return
	}
	var sb strings.Builder
	sb.WriteString("🎨 VAE 列表\n")
	for i, v := range resp.VAEs {
		mark := " "
		if v.ModelName == resp.Current {
			mark = "★"
		}
		sb.WriteString(fmt.Sprintf("%s%d. %s\n", mark, i+1, v.ModelName))
	}
	sb.WriteString("用 #切换VAE 序号 或 名称 切换（Automatic 表示跟随模型）")
	send(ctx, sb.String())
}

func switchVAEHandler(ctx *zero.Ctx) {
	arg := argsOf(ctx)
	if arg == "" {
		send(ctx, "用法：#切换VAE 序号 或 名称")
		return
	}
	target := arg
	if idx, err := strconv.Atoi(arg); err == nil {
		resp, err := apiVAEs()
		if err != nil {
			send(ctx, failText("❌ 获取 VAE 列表失败", err))
			return
		}
		if idx < 1 || idx > len(resp.VAEs) {
			send(ctx, fmt.Sprintf("序号超出范围（1-%d）", len(resp.VAEs)))
			return
		}
		target = resp.VAEs[idx-1].ModelName
	}
	resp, err := apiSwitchVAE(target)
	if err != nil {
		send(ctx, failText("❌ 切换 VAE 失败", err))
		return
	}
	send(ctx, "✅ 当前 VAE："+resp.VAE)
}

func loraListHandler(ctx *zero.Ctx) {
	resp, err := apiLoras()
	if err != nil {
		send(ctx, failText("❌ 获取 Lora 列表失败", err))
		return
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🎨 Lora 列表（%d 个）\n", len(resp.Loras)))
	limit := len(resp.Loras)
	if limit > 60 {
		limit = 60
	}
	for i := 0; i < limit; i++ {
		name := resp.Loras[i].Name
		if len(name) > 40 {
			name = name[:40] + "..."
		}
		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, name))
	}
	if len(resp.Loras) > limit {
		sb.WriteString(fmt.Sprintf("...还有 %d 个\n", len(resp.Loras)-limit))
	}
	sb.WriteString("在提示词里写 <lora:名称:0.8> 即可使用")
	send(ctx, sb.String())
}

func samplerListHandler(ctx *zero.Ctx) {
	resp, err := apiSamplers()
	if err != nil {
		send(ctx, failText("❌ 获取采样器失败", err))
		return
	}
	var names []string
	for _, s := range resp.Samplers {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("🎨 采样器\n")
	for i, name := range names {
		sb.WriteString(name)
		if i%5 == 4 || i == len(names)-1 {
			sb.WriteString("\n")
		} else {
			sb.WriteString("、")
		}
	}
	sb.WriteString("在绘图命令后直接写采样器名字即可")
	send(ctx, sb.String())
}

// ---------- 个人默认参数 ----------

func setDefaultHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	if text == "" {
		send(ctx, "用法：#ap设置默认 横图 步数25 Euler a 负面提示词=xxx")
		return
	}
	p := parseParams(text)
	changed := false
	us := st.UpdateSettings(ctx.Event.UserID, func(u *UserSettings) {
		if p.HasSize {
			u.Width, u.Height = p.Width, p.Height
			u.Orientation = ""
			changed = true
		} else if p.HasOrientation {
			u.Orientation = p.Orientation
			u.Width, u.Height = 0, 0
			changed = true
		}
		if p.HasSteps {
			u.Steps = p.Steps
			changed = true
		}
		if p.HasCFG {
			u.CFG = p.CFG
			changed = true
		}
		if p.HasSampler {
			u.Sampler = p.Sampler
			changed = true
		}
		if p.HasNegative {
			u.Negative = p.Negative
			changed = true
		}
	})
	if !changed {
		send(ctx, "没有识别到可保存的参数。支持：横图/竖图/方图、512x768、步数N、提示词相关性N、Euler a、负面提示词=xxx")
		return
	}
	send(ctx, "✅ 已保存默认参数：\n"+formatUserSettings(us, st.Config()))
}

func viewDefaultHandler(ctx *zero.Ctx) {
	cfg := st.Config()
	us := st.Settings(ctx.Event.UserID)
	job, _ := buildJob("", cfg, us)
	var sb strings.Builder
	sb.WriteString("⚙️ 当前生效的默认参数\n")
	sb.WriteString(fmt.Sprintf("尺寸：%s\n", formatSize(job, drawResponse{})))
	sb.WriteString(fmt.Sprintf("步数：%d\n", job.Steps))
	sb.WriteString(fmt.Sprintf("提示词相关性：%g\n", job.CFG))
	sb.WriteString(fmt.Sprintf("采样器：%s\n", job.Sampler))
	sb.WriteString(fmt.Sprintf("负面提示词：%s\n", job.Negative))
	sb.WriteString("修改用 #ap设置默认")
	send(ctx, sb.String())
}

func formatUserSettings(us UserSettings, cfg Config) string {
	job, _ := buildJob("", cfg, us)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("尺寸：%s\n", formatSize(job, drawResponse{})))
	sb.WriteString(fmt.Sprintf("步数：%d\n", job.Steps))
	sb.WriteString(fmt.Sprintf("提示词相关性：%g\n", job.CFG))
	sb.WriteString(fmt.Sprintf("采样器：%s\n", job.Sampler))
	if us.Negative != "" {
		sb.WriteString("负面提示词：" + us.Negative + "\n")
	}
	return sb.String()
}

func resetDefaultHandler(ctx *zero.Ctx) {
	st.ResetSettings(ctx.Event.UserID)
	send(ctx, "✅ 已重置为全局默认参数")
}

// ---------- 预设 ----------

func listPresetsHandler(ctx *zero.Ctx) {
	presets := st.Presets()
	if len(presets) == 0 {
		send(ctx, "还没有预设。用 #ap添加预设 名字=提示词 添加")
		return
	}
	names := st.PresetNames()
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📦 预设提示词（%d 个）\n", len(names)))
	for i, name := range names {
		prompt := presets[name]
		if len(prompt) > 40 {
			prompt = prompt[:40] + "..."
		}
		sb.WriteString(fmt.Sprintf("%d. %s = %s\n", i+1, name, prompt))
	}
	sb.WriteString("使用：#ap使用预设 名字 额外参数")
	send(ctx, sb.String())
}

func addPresetHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	idx := strings.Index(text, "=")
	if text == "" || idx <= 0 {
		send(ctx, "用法：#ap添加预设 名字=提示词")
		return
	}
	name := strings.TrimSpace(text[:idx])
	prompt := strings.TrimSpace(text[idx+1:])
	if name == "" || prompt == "" {
		send(ctx, "名字或提示词为空")
		return
	}
	st.AddPreset(name, prompt)
	send(ctx, "✅ 已添加预设："+name)
}

func deletePresetHandler(ctx *zero.Ctx) {
	name := argsOf(ctx)
	if name == "" {
		send(ctx, "用法：#ap删除预设 名字")
		return
	}
	if st.DeletePreset(name) {
		send(ctx, "✅ 已删除预设："+name)
	} else {
		send(ctx, "没有这个预设："+name)
	}
}

func usePresetHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	if text == "" {
		send(ctx, "用法：#ap使用预设 名字 额外参数")
		return
	}
	name := text
	extra := ""
	if idx := strings.IndexAny(text, " \t"); idx > 0 {
		name = text[:idx]
		extra = strings.TrimSpace(text[idx+1:])
	}
	prompt, ok := st.Preset(name)
	if !ok {
		send(ctx, "没有这个预设："+name+"\n用 #ap预设列表 查看")
		return
	}
	cfg := st.Config()
	job, _ := buildJob(prompt+" "+extra, cfg, st.Settings(ctx.Event.UserID))
	executeJob(ctx, job)
}

// ---------- 管理员 ----------

func setGlobalHandler(ctx *zero.Ctx) {
	text := argsOf(ctx)
	idx := strings.Index(text, "=")
	if text == "" || idx <= 0 {
		send(ctx, "用法：#ap设置全局 key=value\n可修改："+strings.ReplaceAll(configKeys, "\n", " "))
		return
	}
	key := strings.TrimSpace(text[:idx])
	value := strings.TrimSpace(text[idx+1:])

	var parseErr error
	cfg := st.UpdateConfig(func(c *Config) {
		switch key {
		case "api_base":
			c.APIBase = strings.TrimRight(value, "/")
		case "api_token":
			c.APIToken = value
		case "default_sampler":
			c.DefaultSampler = value
		case "default_negative":
			c.DefaultNegative = value
		case "default_steps":
			if v, err := strconv.Atoi(value); err == nil && v > 0 {
				c.DefaultSteps = v
			} else {
				parseErr = fmt.Errorf("default_steps 需要正整数")
			}
		case "default_cfg":
			if v, err := strconv.ParseFloat(value, 64); err == nil && v > 0 {
				c.DefaultCFG = v
			} else {
				parseErr = fmt.Errorf("default_cfg 需要正数")
			}
		case "max_n":
			if v, err := strconv.Atoi(value); err == nil && v > 0 {
				c.MaxN = v
			} else {
				parseErr = fmt.Errorf("max_n 需要正整数")
			}
		case "max_steps":
			if v, err := strconv.Atoi(value); err == nil && v > 0 {
				c.MaxSteps = v
			} else {
				parseErr = fmt.Errorf("max_steps 需要正整数")
			}
		case "cooldown_seconds":
			if v, err := strconv.Atoi(value); err == nil && v >= 0 {
				c.CooldownSeconds = v
			} else {
				parseErr = fmt.Errorf("cooldown_seconds 需要非负整数")
			}
		case "daily_limit":
			if v, err := strconv.Atoi(value); err == nil && v >= 0 {
				c.DailyLimit = v
			} else {
				parseErr = fmt.Errorf("daily_limit 需要非负整数")
			}
		case "timeout_seconds":
			if v, err := strconv.Atoi(value); err == nil && v > 0 {
				c.TimeoutSeconds = v
			} else {
				parseErr = fmt.Errorf("timeout_seconds 需要正整数")
			}
		case "translate":
			c.Translate = parseBool(value)
		case "nsfw_check":
			c.NSFWCheck = parseBool(value)
		case "nsfw_check_input":
			c.NSFWCheckInput = parseBool(value)
		case "nsfw_strict":
			c.NSFWStrict = parseBool(value)
		case "nsfw_block_ratings":
			c.NSFWBlockRatings = parseRatings(value)
		case "upscale_after":
			if v, err := strconv.ParseFloat(value, 64); err == nil && v >= 0 && v <= 4 {
				c.UpscaleAfter = v
			} else {
				parseErr = fmt.Errorf("upscale_after 需要 0~4 的数字（0/1 表示不超分）")
			}
		case "upscale_model":
			if value == "" {
				parseErr = fmt.Errorf("upscale_model 不能为空")
			} else {
				c.UpscaleModel = value
			}
		default:
			parseErr = fmt.Errorf("未知配置项 %s", key)
		}
	})
	if parseErr != nil {
		send(ctx, "❌ "+parseErr.Error())
		return
	}
	if key == "api_base" || key == "api_token" {
		send(ctx, "✅ 已更新 "+key)
		return
	}
	send(ctx, "✅ 已更新 "+key+"\n"+formatGlobalConfig(cfg))
}

func viewGlobalHandler(ctx *zero.Ctx) {
	send(ctx, formatGlobalConfig(st.Config()))
}

func formatGlobalConfig(cfg Config) string {
	token := cfg.APIToken
	if len(token) > 6 {
		token = token[:4] + "****"
	}
	var sb strings.Builder
	sb.WriteString("⚙️ 全局配置\n")
	sb.WriteString("api_base: " + cfg.APIBase + "\n")
	sb.WriteString("api_token: " + token + "\n")
	sb.WriteString(fmt.Sprintf("default_steps: %d\n", cfg.DefaultSteps))
	sb.WriteString(fmt.Sprintf("default_cfg: %g\n", cfg.DefaultCFG))
	sb.WriteString("default_sampler: " + cfg.DefaultSampler + "\n")
	sb.WriteString(fmt.Sprintf("max_n: %d\n", cfg.MaxN))
	sb.WriteString(fmt.Sprintf("max_steps: %d\n", cfg.MaxSteps))
	sb.WriteString(fmt.Sprintf("cooldown_seconds: %d\n", cfg.CooldownSeconds))
	sb.WriteString(fmt.Sprintf("daily_limit: %d\n", cfg.DailyLimit))
	sb.WriteString(fmt.Sprintf("timeout_seconds: %d\n", cfg.TimeoutSeconds))
	sb.WriteString(fmt.Sprintf("translate: %v\n", cfg.Translate))
	sb.WriteString(fmt.Sprintf("upscale_after: %g\n", cfg.UpscaleAfter))
	sb.WriteString("upscale_model: " + cfg.UpscaleModel + "\n")
	sb.WriteString(fmt.Sprintf("nsfw_check: %v\n", cfg.NSFWCheck))
	sb.WriteString(fmt.Sprintf("nsfw_check_input: %v\n", cfg.NSFWCheckInput))
	sb.WriteString("nsfw_block_ratings: " + strings.Join(cfg.NSFWBlockRatings, ",") + "\n")
	sb.WriteString(fmt.Sprintf("nsfw_strict: %v", cfg.NSFWStrict))
	return sb.String()
}

// parseRatings 解析「general,questionable,explicit」这类逗号/顿号分隔的评级列表。
func parseRatings(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ' '
	})
	out := make([]string, 0, len(fields))
	for _, item := range fields {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func parseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on", "是", "开":
		return true
	default:
		return false
	}
}

// looksSDXL 用模型名粗判是否 SDXL——6G 显存下这类模型会慢很多，提示一下用户。
func looksSDXL(name string) bool {
	n := strings.ToLower(name)
	for _, marker := range []string{"sdxl", "sd_xl", "sd-xl", "xl", "animagine", "illustrious", "pony"} {
		if strings.Contains(n, marker) {
			return true
		}
	}
	return false
}

// checkImageSafety 调服务端做违规判定；返回 safe=false 表示这张图不该发出去。
func checkImageSafety(imageB64 string, cfg Config) (nsfwResponse, bool) {
	if !cfg.NSFWCheck || imageB64 == "" {
		return nsfwResponse{}, true
	}
	block := cfg.NSFWBlockRatings
	if len(block) == 0 {
		block = []string{"questionable", "explicit"}
	}
	resp, err := apiNSFWCheck(imageB64, block)
	if err != nil {
		// 检测器挂了：默认放行（避免整个机器人没法画图），严格模式下宁可错杀
		return nsfwResponse{Error: err.Error()}, !cfg.NSFWStrict
	}
	blocked := resp.Blocked
	if !blocked {
		for _, item := range block {
			if strings.EqualFold(item, resp.Rating) {
				blocked = true
				break
			}
		}
	}
	return resp, !blocked
}

func ratingText(resp nsfwResponse) string {
	if resp.Rating != "" {
		return resp.Rating
	}
	return "unknown"
}
