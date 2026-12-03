// Package custom 注册用户自定义插件于此
package custom

import (
	// aipainting: Stable Diffusion 绘图插件，依赖本机启动的 Zerobot API
	_ "github.com/FloatTech/ZeroBot-Plugin/custom/plugin/aipainting" // AI绘图(Stable Diffusion)
)
