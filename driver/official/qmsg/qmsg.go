// Package qmsg 提供 QQ 官方机器人（QQBot）专用消息段的构造器。
//
// ZeroBot 的消息段是 {Type, Data} 结构，官方驱动会识别以下自定义段：
//
//   - markdown: Data["content"] 为原始 markdown 文本，以 msg_type=2 发送；
//   - keyboard: Data["id"] 为平台模板 id，或 Data["content"] 为
//     {"rows":[{"buttons":[...]}]} 的 JSON，用于给 markdown 消息附加按钮；
//   - music: 驱动会自动转换为 markdown 卡片 + 跳转按钮，无需插件改动。
//
// 官方接口规定只有 markdown 消息支持消息按钮，因此键盘段必须与 markdown 段
// 一起发送（只有键盘没有 markdown 时，驱动会把同一条消息的文本升级为 markdown）。
//
// 这些段只对 QQ 官方机器人（mode=qbot）生效；个人 QQ（OneBot）驱动会忽略
// 未知段，因此插件可以放心直接使用，但更稳妥的做法是只在 qbot 模式下构造。
package qmsg

import (
	"encoding/json"

	"github.com/wdvxdr1123/ZeroBot/message"
)

// 按钮 action.type 取值。
const (
	ButtonLink     = 0 // 跳转按钮（http / 小程序 scheme）
	ButtonCallback = 1 // 回调按钮（点击后回调后台并下发 INTERACTION_CREATE）
	ButtonCommand  = 2 // 指令按钮（自动在输入框插入 @机器人 data）
)

// 按钮 action.permission.type 取值。
const (
	PermissionSpecifiedUser = 0 // 仅指定用户可用
	PermissionAdmin         = 1 // 仅管理员可用
	PermissionEveryone      = 2 // 所有人可用
	PermissionRole          = 3 // 指定身份组（仅频道）
)

// 按钮 render_data.style 取值。
const (
	StyleGray        = 0 // 灰色线框
	StyleBlue        = 1 // 蓝色线框
	StyleRedOnWhite  = 3 // 白底红字
	StyleWhiteOnBlue = 4 // 蓝底白字
)

const unsupportedTips = "当前QQ版本不支持该按钮，请升级后重试"

// Markdown 返回一段 markdown 消息段。
//
// 支持标题、加粗、斜体、删除线、链接、图片、列表、引用、分割线、换行。
// 图片必须是公网可直接访问的 https URL，平台会下载转存。
func Markdown(content string) message.Segment {
	return message.Segment{
		Type: "markdown",
		Data: map[string]string{"content": content},
	}
}

// Template 返回使用平台「消息按钮模板」id 的键盘段。
func Template(id string) message.Segment {
	return message.Segment{
		Type: "keyboard",
		Data: map[string]string{"id": id},
	}
}

// Keyboard 返回内联自定义按钮的键盘段。
//
// 官方限制：最多 5 行，每行最多 5 个按钮，超出部分会被驱动截断。
func Keyboard(rows ...[]Button) message.Segment {
	content := KeyboardContent{Rows: make([]KeyboardRow, 0, len(rows))}
	for _, row := range rows {
		content.Rows = append(content.Rows, KeyboardRow{Buttons: row})
	}
	b, err := json.Marshal(content)
	if err != nil {
		b = []byte(`{"rows":[]}`)
	}
	return message.Segment{
		Type: "keyboard",
		Data: map[string]string{"content": string(b)},
	}
}

// Row 把若干按钮组合成一行。
func Row(buttons ...Button) []Button { return buttons }

// KeyboardContent 是官方 keyboard.content 的 JSON 结构。
type KeyboardContent struct {
	Rows []KeyboardRow `json:"rows"`
}

// KeyboardRow 是官方键盘的一行，最多 5 个按钮。
type KeyboardRow struct {
	Buttons []Button `json:"buttons"`
}

// Button 是官方消息按钮结构。
type Button struct {
	ID         string     `json:"id"`
	RenderData RenderData `json:"render_data"`
	Action     Action     `json:"action"`
}

// RenderData 控制按钮外观。
type RenderData struct {
	Label        string `json:"label"`
	VisitedLabel string `json:"visited_label"`
	Style        int    `json:"style"`
}

// Action 控制按钮行为。
type Action struct {
	Type          int        `json:"type"`
	Permission    Permission `json:"permission"`
	Data          string     `json:"data"`
	UnsupportTips string     `json:"unsupport_tips,omitempty"`
	Enter         bool       `json:"enter,omitempty"`
	Reply         bool       `json:"reply,omitempty"`
}

// Permission 控制按钮可见/可用范围。
type Permission struct {
	Type int `json:"type"`
}

// Link 构造跳转按钮（点击打开链接）。
func Link(label, url string) Button {
	b := newButton(label, ButtonLink, url)
	b.RenderData.Style = StyleBlue
	return b
}

// Command 构造指令按钮：点击后在输入框插入「@机器人 data」，由用户确认发送。
func Command(label, data string) Button {
	b := newButton(label, ButtonCommand, data)
	b.Action.Enter = true
	return b
}

// Callback 构造回调按钮：点击后平台下发 INTERACTION_CREATE，
// 驱动会自动调用 PUT /interactions/{id} 结束客户端的 loading 状态。
func Callback(label, data string) Button {
	b := newButton(label, ButtonCallback, data)
	b.RenderData.Style = StyleGray
	return b
}

func newButton(label string, typ int, data string) Button {
	if label == "" {
		label = "按钮"
	}
	return Button{
		// ID 由官方驱动按行列位置补齐，保证同一键盘内唯一。
		RenderData: RenderData{
			Label:        label,
			VisitedLabel: label,
			Style:        StyleGray,
		},
		Action: Action{
			Type:          typ,
			Permission:    Permission{Type: PermissionEveryone},
			Data:          data,
			UnsupportTips: unsupportedTips,
		},
	}
}
