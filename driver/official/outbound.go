package official

import (
	"sync"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
)

// OutboundImage 是一条即将发送的图片，供内容审核使用。
type OutboundImage struct {
	File   string // 原始来源：http(s) URL、base64:// 数据或本地文件路径
	Target string // 群 / 用户 openid
	Group  bool   // 是否群消息
}

// outboundImageAuditor 出站图片审核器：返回 false 表示违规，图片将被拦截不发送。
var outboundImageAuditor atomic.Value // func(OutboundImage) bool

// SetOutboundImageAuditor 注册出站图片审核器。未注册时所有图片直接放行。
func SetOutboundImageAuditor(f func(OutboundImage) bool) {
	if f == nil {
		return
	}
	outboundImageAuditor.Store(f)
}

// auditOutboundImages 过滤违规图片：仅审核图片类型，其他媒体原样保留。
// 审核器为 nil 或 panic 时放行，保证消息链路可用。
func (d *Driver) auditOutboundImages(kind, targetOpenID string, media []outMedia) []outMedia {
	v := outboundImageAuditor.Load()
	if v == nil {
		return media
	}
	audit, ok := v.(func(OutboundImage) bool)
	if !ok {
		return media
	}
	kept := make([]outMedia, 0, len(media))
	for _, m := range media {
		if m.fileType != 1 {
			kept = append(kept, m)
			continue
		}
		passed := true
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Warnf("[official] 出站图片审核器 panic，已放行: %v", r)
					passed = true
				}
			}()
			passed = audit(OutboundImage{File: m.file, Target: targetOpenID, Group: kind == "group"})
		}()
		if !passed {
			log.Warnf("[official] 出站图片被内容审核拦截: target=%s file=%.120s", targetOpenID, m.file)
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// lastOutboundRef 记录机器人在某个群最近一条发出的消息。
type lastOutboundRef struct {
	mid int64
	at  time.Time
}

var (
	lastOutboundMu sync.Mutex
	lastOutbound   = map[int64]lastOutboundRef{}
)

// noteLastOutbound 更新群的最近出站消息（供撤回使用）。
func noteLastOutbound(groupID, mid int64, at time.Time) {
	lastOutboundMu.Lock()
	lastOutbound[groupID] = lastOutboundRef{mid: mid, at: at}
	lastOutboundMu.Unlock()
}

// LastOutboundMessage 返回机器人在该群最近一条出站消息的合成消息 ID 与发送时间。
// 官方平台不提供入群消息的引用 ID，撤回命令按「最近一条机器人消息」定位。
func LastOutboundMessage(groupID int64) (messageID int64, at time.Time, ok bool) {
	lastOutboundMu.Lock()
	defer lastOutboundMu.Unlock()
	ref, exists := lastOutbound[groupID]
	if !exists || ref.mid == 0 {
		return 0, time.Time{}, false
	}
	return ref.mid, ref.at, true
}
