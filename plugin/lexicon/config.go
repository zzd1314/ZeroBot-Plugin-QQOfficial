package lexicon

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 是词库插件的运行配置，对应数据目录下的 lexicon_config.json
type Config struct {
	LexiconDir    string  `json:"lexicon_dir"`     // 词库目录，默认数据目录下 lexicon
	DatabaseDir   string  `json:"database_dir"`    // 数据目录，默认数据目录下 database
	DownloadDir   string  `json:"download_dir"`    // 下载目录，默认数据目录下 download
	BotUin        int64   `json:"bot_uin"`         // 强制指定机器人QQ（0 表示按事件的 self_id 自动选择）
	LoadAll       bool    `json:"load_all"`        // 忽略账号目录，加载 lexicon 下所有子目录
	Owners        []int64 `json:"owners"`          // 额外的机器人主人
	HTTPTimeout   int     `json:"http_timeout"`    // HTTP 超时（秒），默认 30
	MaxOutputRune int     `json:"max_output_rune"` // 单条消息最大字符数，默认 4500
	Debug         bool    `json:"debug"`           // 输出调试日志

	dataRoot string // 插件数据根目录，不写入配置
}

var cfg = Config{
	LexiconDir:    "lexicon",
	DatabaseDir:   "database",
	DownloadDir:   "download",
	HTTPTimeout:   30,
	MaxOutputRune: 4500,
}

// loadConfig 从插件数据目录读取 lexicon_config.json，
// 未配置的目录默认落在数据目录下的 lexicon/database/download。
func loadConfig(dataFolder string) {
	cfg.LexiconDir = ""
	cfg.DatabaseDir = ""
	cfg.DownloadDir = ""

	for _, name := range []string{filepath.Join(dataFolder, "lexicon_config.json"), "lexicon_config.json"} {
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if err = json.Unmarshal(b, &cfg); err != nil {
			log.Printf("[lexicon] 读取配置 %s 失败: %v", name, err)
			continue
		}
		log.Printf("[lexicon] 已加载配置 %s", name)
		break
	}
	cfg.LexiconDir = resolveDir(dataFolder, cfg.LexiconDir, "lexicon")
	cfg.DatabaseDir = resolveDir(dataFolder, cfg.DatabaseDir, "database")
	cfg.DownloadDir = resolveDir(dataFolder, cfg.DownloadDir, "download")
	cfg.dataRoot = absPath(dataFolder)
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 30
	}
	if cfg.MaxOutputRune <= 0 {
		cfg.MaxOutputRune = 4500
	}
	if err := os.MkdirAll(cfg.LexiconDir, 0o755); err != nil {
		log.Printf("[lexicon] 创建词库目录 %s 失败: %v", cfg.LexiconDir, err)
	}
}

// resolveDir 空值取数据目录下的默认子目录；相对路径同样以数据目录为基准
func resolveDir(dataFolder, dir, def string) string {
	if dir == "" {
		dir = def
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(dataFolder, dir)
	}
	return dir
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

func (c *Config) lexiconRoot() string  { return absPath(c.LexiconDir) }
func (c *Config) databaseRoot() string { return absPath(c.DatabaseDir) }
func (c *Config) downloadRoot() string { return absPath(c.DownloadDir) }

// dataBase 返回插件数据根目录（data/lexicon），用于词库资源的上级目录回退
func (c *Config) dataBase() string {
	if c.dataRoot != "" {
		return c.dataRoot
	}
	return filepath.Dir(c.lexiconRoot())
}

func parseOwnerList(s string) []int64 {
	var out []int64
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';' || r == '，'
	}) {
		if v, err := strconv.ParseInt(part, 10, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}
