package official

import (
	"encoding/json"
	"hash/crc64"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	// minSyntheticID 合成 ID 的下界（大于 0xffffffff），
	// 避免与真实 QQ 号/群号重叠。
	minSyntheticID = int64(0x1_0000_0000)
)

// SyntheticID 将 QQ 官方机器人返回的 openid 转换为稳定的正整数 ID。
//
// QQ 官方机器人接口只返回 openid，不返回真实 QQ 号，而 ZeroBot 的
// 事件/API 全部使用 int64 作为用户与群标识。这里使用 crc64(ISO)
// 生成与真实号码区间错开的合成 ID（与 ZeroBot 处理 guild 消息的方式一致）。
func SyntheticID(openid string) int64 {
	crc := crc64.New(crc64.MakeTable(crc64.ISO))
	_, _ = crc.Write([]byte(openid))
	r := int64(crc.Sum64() & 0x7fff_ffff_ffff_ffff) // 确保为正数
	if r < minSyntheticID {
		r |= minSyntheticID
	}
	return r
}

// idMapper 负责 openid 与 int64 ID 之间的双向映射。
//
// 如果配置了 user_map / group_map，则优先使用真实 QQ 号/群号，
// 这样 JM 注册、musicdl、超级用户等依赖真实号码的功能可以正常工作；
// 未配置的 openid 使用 SyntheticID 生成的合成 ID。
type idMapper struct {
	mu sync.RWMutex

	userQQ     map[string]int64              // openid -> 真实 QQ
	groupQQ    map[string]int64              // group_openid -> 真实群号
	users      map[int64]string              // ID -> openid
	groups     map[int64]string              // 群 ID -> group_openid
	members    map[string]map[int64]struct{} // group_openid -> 见过的成员
	selfID     int64
	selfOpenID string
	// cachePath 群映射持久化文件；为空表示不落盘（测试场景）
	cachePath string
}

func newIDMapper(c *Config) *idMapper {
	m := &idMapper{
		userQQ:  make(map[string]int64, len(c.UserMap)),
		groupQQ: make(map[string]int64, len(c.GroupMap)),
		users:   make(map[int64]string, len(c.UserMap)),
		groups:  make(map[int64]string, len(c.GroupMap)),
		members: make(map[string]map[int64]struct{}),
	}
	for openid, qq := range c.UserMap {
		openid = strings.TrimSpace(openid)
		if openid == "" || qq <= 0 {
			continue
		}
		m.userQQ[openid] = qq
		m.users[qq] = openid
	}
	for openid, gid := range c.GroupMap {
		openid = strings.TrimSpace(openid)
		if openid == "" || gid <= 0 {
			continue
		}
		m.groupQQ[openid] = gid
		m.groups[gid] = openid
	}
	return m
}

// setSelf 记录机器人自身的 openid 与 self_id。
func (m *idMapper) setSelf(selfID int64, openid string) {
	m.mu.Lock()
	m.selfID = selfID
	m.selfOpenID = openid
	m.mu.Unlock()
}

func (m *idMapper) self() (int64, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selfID, m.selfOpenID
}

// user 返回 openid 对应的 int64 ID；mapped 表示是否命中 user_map。
func (m *idMapper) user(openid string) (id int64, mapped bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if qq, ok := m.userQQ[openid]; ok {
		m.users[qq] = openid
		return qq, true
	}
	id = SyntheticID(openid)
	m.users[id] = openid
	return id, false
}

// group 返回 group_openid 对应的 int64 群号；mapped 表示是否命中 group_map。
// 首次见到的群会把映射写入磁盘，重启后仍可主动发送消息。
func (m *idMapper) group(openid string) (id int64, mapped bool) {
	m.mu.Lock()
	if gid, ok := m.groupQQ[openid]; ok {
		m.groups[gid] = openid
		m.mu.Unlock()
		return gid, true
	}
	id = SyntheticID(openid)
	_, existed := m.groups[id]
	m.groups[id] = openid
	m.mu.Unlock()
	if !existed {
		m.persistGroups()
	}
	return id, false
}

// loadGroupCache 恢复上次运行见过的群映射，供重启后主动推送消息使用。
// 必须在 newIDMapper 之后、接收事件之前调用。
func (m *idMapper) loadGroupCache() {
	if m.cachePath == "" {
		return
	}
	b, err := os.ReadFile(m.cachePath)
	if err != nil {
		return
	}
	var data map[string]string
	if err = json.Unmarshal(b, &data); err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for gidStr, openid := range data {
		gid, err := strconv.ParseInt(gidStr, 10, 64)
		if err != nil || gid <= 0 || openid == "" {
			continue
		}
		// 配置的 group_map 优先
		if _, ok := m.groups[gid]; ok {
			continue
		}
		m.groups[gid] = openid
	}
}

// persistGroups 把群映射快照写入磁盘（新群首次出现时调用）。
func (m *idMapper) persistGroups() {
	if m.cachePath == "" {
		return
	}
	m.mu.RLock()
	data := make(map[string]string, len(m.groups))
	for gid, openid := range m.groups {
		data[strconv.FormatInt(gid, 10)] = openid
	}
	m.mu.RUnlock()
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}
	if err = os.MkdirAll(filepath.Dir(m.cachePath), 0o755); err != nil {
		return
	}
	tmp := m.cachePath + ".tmp"
	if err = os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, m.cachePath)
}

// userOpenID 通过 int64 用户 ID 反查 openid。
func (m *idMapper) userOpenID(id int64) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	openid, ok := m.users[id]
	return openid, ok
}

// groupOpenID 通过 int64 群号反查 group_openid。
func (m *idMapper) groupOpenID(id int64) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	openid, ok := m.groups[id]
	return openid, ok
}

// addMember 记录某个群出现过的成员，用于 get_group_member_list。
func (m *idMapper) addMember(groupOpenID string, uid int64) {
	m.mu.Lock()
	set, ok := m.members[groupOpenID]
	if !ok {
		set = make(map[int64]struct{})
		m.members[groupOpenID] = set
	}
	set[uid] = struct{}{}
	m.mu.Unlock()
}

// membersOf 返回某个群出现过的成员 ID。
func (m *idMapper) membersOf(groupOpenID string) []int64 {
	m.mu.RLock()
	set := m.members[groupOpenID]
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// userName 返回用于展示的用户名。官方接口不提供昵称，
// 未映射用户只暴露 openid 的尾部，避免日志/消息里出现超长串。
func (m *idMapper) userName(id int64) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if id == m.selfID {
		return "QQ官方机器人"
	}
	if openid, ok := m.users[id]; ok {
		return displayName(openid)
	}
	return strconv.FormatInt(id, 10)
}

func (m *idMapper) groupName(id int64) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if openid, ok := m.groups[id]; ok {
		return "QQ官方群 " + displayName(openid)
	}
	return "QQ官方群"
}

// knownUsers 返回已经见过的用户 ID（含配置映射）。
func (m *idMapper) knownUsers() []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]int64, 0, len(m.users))
	for id := range m.users {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// knownGroups 返回已经见过的群 ID（含配置映射）。
func (m *idMapper) knownGroups() []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]int64, 0, len(m.groups))
	for id := range m.groups {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// displayName 生成简短展示名。
func displayName(openid string) string {
	if len(openid) <= 10 {
		return openid
	}
	return "用户" + openid[len(openid)-6:]
}
