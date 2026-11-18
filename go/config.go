package main

// config.go — 配置读取与运行时长格式化。

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// 17865 已被 WorkBuddy 网关占用，这里固定走 17867。
const defaultListen = "127.0.0.1:17867"

type Config struct {
	Listen      string `json:"listen"`
	APIKey      string `json:"api_key"`
	Nation      string `json:"nation"`
	Password    string `json:"password"`
	MaxAttempts int    `json:"max_attempts"`
	AutoStart   bool   `json:"auto_start"`
}

func defaultConfig() Config {
	return Config{Listen: defaultListen, Nation: "86", MaxAttempts: 3, AutoStart: true}
}

var (
	cfgMu sync.RWMutex
	cfg   Config
)

// LoadConfig 读配置文件；文件不存在时用默认值（不报错，首次启动可跑）。
func LoadConfig(path string) (Config, error) {
	c := defaultConfig()
	b, err := os.ReadFile(path)
	if err == nil {
		if e := json.Unmarshal(b, &c); e != nil {
			return c, e
		}
	} else if !os.IsNotExist(err) {
		return c, err
	}
	if c.Listen == "" {
		c.Listen = defaultListen
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 3
	}
	if c.Nation == "" {
		c.Nation = "86"
	}
	cfgMu.Lock()
	cfg = c
	cfgMu.Unlock()
	return c, nil
}

func getCfg() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg
}

// fmtDur 把时长格式化成 3d2h / 2h13m / 13m20s / 20s，面板与日志共用。
func fmtDur(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 60 {
		return itoa(s) + "s"
	}
	m := s / 60
	if m < 60 {
		return itoa(m) + "m" + pad2(s%60) + "s"
	}
	h := m / 60
	if h < 24 {
		return itoa(h) + "h" + pad2(m%60) + "m"
	}
	return itoa(h/24) + "d" + pad2(h%24) + "h"
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func pad2(v int64) string {
	if v < 10 {
		return "0" + itoa(v)
	}
	return itoa(v)
}
