package lexicon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var (
	storeMu    sync.Mutex
	storeLocks = map[string]*sync.RWMutex{}
	processDir = func() string {
		wd, err := os.Getwd()
		if err != nil {
			return "."
		}
		return wd
	}()
)

func lockStore(path string) *sync.RWMutex {
	storeMu.Lock()
	defer storeMu.Unlock()
	if l, ok := storeLocks[path]; ok {
		return l
	}
	l := &sync.RWMutex{}
	storeLocks[path] = l
	return l
}

func cleanRel(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimPrefix(rel, "/")
	for strings.HasPrefix(rel, "../") {
		rel = strings.TrimPrefix(rel, "../")
	}
	return rel
}

func mapEnginePath(path string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	lower := strings.ToLower(p)
	switch {
	case strings.HasPrefix(lower, "/机器人下载/"), strings.HasPrefix(lower, "c:/机器人下载/"):
		i := strings.Index(p, "机器人下载/")
		rest := p[i+len("机器人下载/"):]
		return filepath.Join(cfg.downloadRoot(), filepath.FromSlash(rest))
	case strings.HasPrefix(lower, "/storage/emulated/0/secluded/"):
		rest := p[len("/storage/emulated/0/secluded/"):]
		return filepath.Join(processDir, "Secluded", filepath.FromSlash(rest))
	}
	return filepath.FromSlash(p)
}

// resolveLocalFile 解析词库引用的本地资源路径。
// 词库放在 data/lexicon/lexicon 时，%图片路径% 会指到该子目录，
// 但图片/字体通常放在上一级 data/lexicon，这里做多级回退。
func resolveLocalFile(raw string) string {
	p := mapEnginePath(strings.TrimSpace(raw))
	if p == "" {
		return p
	}
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "base64://") || strings.HasPrefix(lower, "file://") {
		return p
	}
	var candidates []string
	add := func(v string) {
		if v == "" {
			return
		}
		v = filepath.Clean(v)
		for _, c := range candidates {
			if c == v {
				return
			}
		}
		candidates = append(candidates, v)
	}
	if filepath.IsAbs(p) {
		add(p)
		root := cfg.lexiconRoot()
		if rel, err := filepath.Rel(root, p); err == nil && rel != "." && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			// 词库目录下找不到时，回退到插件数据目录的同一相对位置
			add(filepath.Join(cfg.dataBase(), rel))
		}
	} else {
		add(p)
		add(filepath.Join(processDir, p))
		add(filepath.Join(cfg.lexiconRoot(), p))
		add(filepath.Join(cfg.dataBase(), p))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return candidates[0]
}

func writePath(uin int64, rel string) string {
	rel = cleanRel(rel)
	if uin > 0 {
		return filepath.Join(cfg.databaseRoot(), strconv.FormatInt(uin, 10), filepath.FromSlash(rel))
	}
	return filepath.Join(cfg.databaseRoot(), filepath.FromSlash(rel))
}

func readPaths(uin int64, rel string) []string {
	rel = cleanRel(rel)
	var out []string
	if uin > 0 {
		out = append(out, filepath.Join(cfg.lexiconRoot(), strconv.FormatInt(uin, 10), "database", filepath.FromSlash(rel)))
	}
	out = append(out, filepath.Join(cfg.databaseRoot(), filepath.FromSlash(rel)))
	if uin > 0 {
		out = append(out, filepath.Join(cfg.databaseRoot(), strconv.FormatInt(uin, 10), filepath.FromSlash(rel)))
	}
	return out
}

func mergeKV(dst, src map[string]string) {
	for k, v := range src {
		dst[k] = v
	}
}

// mergedKV 合并旧引擎数据库、公共数据库和当前机器人数据库，后者覆盖前者
func mergedKV(uin int64, rel string) map[string]string {
	out := map[string]string{}
	for _, p := range readPaths(uin, rel) {
		mergeKV(out, readKVFile(p))
	}
	return out
}

func readKVFile(path string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			out[line] = ""
			continue
		}
		out[line[:idx]] = line[idx+1:]
	}
	return out
}

func writeKVFile(path string, m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var sb strings.Builder
	for k, v := range m {
		v = strings.ReplaceAll(v, "\r", "")
		v = strings.ReplaceAll(v, "\n", "\\n")
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(v)
		sb.WriteByte('\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func storeGet(uin int64, rel, key, def string) string {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.RLock()
	defer l.RUnlock()
	m := mergedKV(uin, rel)
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

func storeHas(uin int64, rel, key string) bool {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.RLock()
	defer l.RUnlock()
	_, ok := mergedKV(uin, rel)[key]
	return ok
}

func storeSet(uin int64, rel, key, value string) error {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.Lock()
	defer l.Unlock()
	var m map[string]string
	if _, err := os.Stat(path); err == nil {
		m = readKVFile(path)
	} else {
		m = mergedKV(uin, rel)
	}
	m[key] = value
	return writeKVFile(path, m)
}

func storeDel(uin int64, rel, key string) error {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.Lock()
	defer l.Unlock()
	m := mergedKV(uin, rel)
	delete(m, key)
	return writeKVFile(path, m)
}

func storeClear(uin int64, rel string) error {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.Lock()
	defer l.Unlock()
	// 写一个空文件来覆盖旧的兜底数据；没有旧数据时直接删除
	if len(readPaths(uin, rel)) > 1 {
		return writeKVFile(path, map[string]string{})
	}
	return os.Remove(path)
}

func storeMap(uin int64, rel string) map[string]string {
	path := writePath(uin, rel)
	l := lockStore(path)
	l.RLock()
	defer l.RUnlock()
	return mergedKV(uin, rel)
}

func storeDeletePath(path string) error {
	p := mapEnginePath(path)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cfg.databaseRoot(), cleanRel(path))
	}
	return os.RemoveAll(p)
}
