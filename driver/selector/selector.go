// Package selector 根据配置文件的 mode 字段选择 ZeroBot 通信驱动。
//
//	mode = "qq"    使用 ws/wss 连接个人 QQ（OneBot 实现）
//	mode = "qbot"  使用 QQ 官方机器人（QQBot OpenAPI + WebSocket 网关）
//
// 为兼容旧配置，personal 等同 qq，official 等同 qbot。
package selector

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/driver"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
)

// currentMode 记录 Build 之后实际生效的驱动模式（"qq" 或 "qbot"），
// 供插件判断两端能力差异（例如只有官方机器人支持消息按钮）。
var currentMode atomic.Value

// Mode 返回当前生效的驱动模式；未调用 Build 时返回空串。
func Mode() string {
	if v, ok := currentMode.Load().(string); ok {
		return v
	}
	return ""
}

// Config 对应 config.json 的完整结构。
type Config struct {
	Mode            string             `json:"mode"`
	Z               zero.Config        `json:"zero"`
	W               []*driver.WSClient `json:"ws"`
	S               []*driver.WSServer `json:"wss"`
	Official        *official.Config   `json:"official"`
	ForceBase64File bool               `json:"force_base64_file"`
}

// Load 读取并解析配置文件，兼容 UTF-8 BOM、// 行注释与 /* */ 块注释。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := unmarshalConfig(data, &c); err != nil {
		return nil, fmt.Errorf("配置文件 %s 不是合法 JSON: %w", path, err)
	}
	return &c, nil
}

// unmarshalConfig 解析 JSON/JSONC，忽略 BOM 与注释，但保留字符串内的 // 与 /*。
func unmarshalConfig(data []byte, v any) error {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = stripJSONComments(data)
	return json.Unmarshal(data, v)
}

// stripJSONComments 去掉 JSON 中的 // 与 /* */ 注释。
func stripJSONComments(src []byte) []byte {
	out := make([]byte, 0, len(src))
	for i := 0; i < len(src); {
		c := src[i]
		if c == '"' {
			// 字符串整体保留，避免把 ws://、http:// 当成注释。
			out = append(out, c)
			i++
			for i < len(src) {
				out = append(out, src[i])
				if src[i] == '\\' {
					i++
					if i < len(src) {
						out = append(out, src[i])
						i++
					}
					continue
				}
				if src[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			out = append(out, ' ')
			i += 2
			for i < len(src) && src[i] != '\n' && src[i] != '\r' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			out = append(out, ' ')
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' || src[i] == '\r' {
					out = append(out, src[i])
				}
				i++
			}
			if i+1 < len(src) {
				i += 2
			} else {
				i = len(src)
			}
			continue
		}
		out = append(out, c)
		i++
	}
	return out
}

// Build 按 Mode 构建 c.Z.Driver，并合并官方机器人的超级用户/昵称。
func (c *Config) Build() error {
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	switch mode {
	case "", "qq", "personal":
		mode = "qq"
	case "qbot", "official":
		mode = "qbot"
	default:
		return fmt.Errorf("未知 mode %q（可选 qq=个人QQ / qbot=QQ官方机器人；兼容旧值 personal/official）", c.Mode)
	}
	c.Mode = mode
	currentMode.Store(mode)
	switch mode {
	case "qq":
		drivers := make([]zero.Driver, 0, len(c.W)+len(c.S))
		for _, w := range c.W {
			if w != nil {
				drivers = append(drivers, w)
			}
		}
		for _, s := range c.S {
			if s != nil {
				drivers = append(drivers, s)
			}
		}
		if len(drivers) == 0 {
			return errors.New("mode=qq 但 ws/wss 均未配置")
		}
		c.Z.Driver = drivers
	case "qbot":
		if c.Official == nil {
			return errors.New("mode=qbot 但缺少 official 配置段")
		}
		if err := c.Official.Check(); err != nil {
			return err
		}
		c.Z.Driver = []zero.Driver{official.New(c.Official)}
		c.Z.SuperUsers = append(c.Z.SuperUsers, c.Official.SuperUserIDs()...)
		for _, n := range c.Official.Nickname {
			if n = strings.TrimSpace(n); n != "" {
				c.Z.NickName = append(c.Z.NickName, n)
			}
		}
	}
	c.Z.SuperUsers = DedupIDs(c.Z.SuperUsers)
	return nil
}

// DedupIDs 去重并剔除 0。
func DedupIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := ids[:0]
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// MergeIDs 合并两组 ID 并去重。
func MergeIDs(ids []int64, extra ...int64) []int64 {
	return DedupIDs(append(ids, extra...))
}
