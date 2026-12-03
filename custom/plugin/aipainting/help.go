package aipainting

const helpText = `AI 绘图（Stable Diffusion / Zerobot API）

【画图】
#绘图 提示词 可选参数
别名：#咏唱 / #绘画 / /绘图
参数（可写在提示词后面）：
  横图 / 竖图 / 方图      选择画幅（默认竖图）
  512x768                指定宽高
  步数20                 迭代步数
  种子123456             固定种子（不写则随机）
  2张                    一次画几张（受配置上限限制）
  Euler a                指定采样器
  提示词相关性7           CFG
  重绘幅度0.6            图生图重绘幅度
  Hires倍数1.5           高清修复倍数（6G 显存建议不超过 1.5）
  负面提示词=xxx         自定义负面提示词
示例：
  #绘图 1girl, 白裙, 樱花, 长发 横图 步数25 Euler a

【继续画】
#再来一张               用上一条提示词和参数再画一张（自动换种子）
#重绘 提示词            发图或回复图片时使用，对图片做图生图
#二次元的我             把你的 QQ 头像二次元化

【图片工具】
#鉴赏                  发图或回复图片，返回 Danbooru 标签和 NSFW 评级
#大清晰术 2            发图或回复图片，放大 2 倍
#ap翻译 中文提示词       手动翻译成 Danbooru 英文 tag
#ap状态                 查看 GPU、显存、当前模型、队列状态

【模型与参数】
#模型列表 [页码]        列出可用大模型
#切换模型 序号 或 关键词  切换大模型（6G 卡切换会比较慢）
#VAE列表 / #切换VAE 名称
#Lora列表               列出可用 Lora
#采样器列表             列出可用采样器

【个人默认参数】
#ap设置默认 横图 步数25 Euler a 负面提示词=xxx
#ap查看默认参数
#ap重置默认参数

【预设提示词】
#ap预设列表
#ap添加预设 名字=提示词
#ap使用预设 名字 额外参数
#ap删除预设 名字

【管理员】
#ap设置全局 key=value    例：#ap设置全局 cooldown_seconds=30
#ap查看全局参数
可修改：api_base、api_token、default_steps、default_cfg、default_sampler、
default_negative、max_n、max_steps、cooldown_seconds、daily_limit、translate、
upscale_after、upscale_model、
nsfw_check、nsfw_check_input、nsfw_block_ratings、nsfw_strict

【画质】
默认出图后自动 2 倍超分（R-ESRGAN 4x+ Anime6B），比高清修复快得多。
  #ap设置全局 upscale_after=0     关闭超分（最快）
  #ap设置全局 upscale_after=2     出图后再放大 2 倍

【违规检测】
出图后会先过一遍 WD14 评级，命中拦截等级就不发出去（防 QQ 封号）。
默认拦截 questionable/explicit，sensitive 放行。检测器连不上时默认放行，
可设 nsfw_strict=true 改为宁可错杀。
  #ap设置全局 nsfw_check=false              关闭检测（不建议）
  #ap设置全局 nsfw_block_ratings=sensitive,questionable,explicit  更严格
  #ap设置全局 nsfw_block_ratings=explicit    只拦最露骨的`

const configKeys = `api_base, api_token, default_steps, default_cfg, default_sampler,
default_negative, max_n, max_steps, cooldown_seconds, daily_limit,
timeout_seconds, translate, upscale_after, upscale_model,
nsfw_check, nsfw_check_input, nsfw_block_ratings, nsfw_strict`
