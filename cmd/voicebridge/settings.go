package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
)

type clientSettings struct {
	Relay     string `json:"relay"`
	AccessKey string `json:"access_key"`
}

func loadSettings(path, relayOverride string) (clientSettings, error) {
	c := clientSettings{Relay: defaultRelay, AccessKey: os.Getenv("VOICEBRIDGE_ACCESS_KEY")}
	if v := os.Getenv("VOICEBRIDGE_RELAY"); v != "" {
		c.Relay = v
	}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return c, errors.New("无法读取客户端配置文件，请检查 --config 指定的路径")
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&c) != nil || decoder.Decode(new(any)) != io.EOF {
			return c, errors.New("客户端配置需要合法 JSON，字段为 relay 和 access_key")
		}
	}
	if relayOverride != "" {
		c.Relay = relayOverride
	}
	c.Relay = strings.TrimSpace(c.Relay)
	c.AccessKey = strings.TrimSpace(c.AccessKey)
	if c.Relay == "" || len(c.AccessKey) < 32 {
		return c, errors.New("请配置自己的中继地址和接入密钥。使用 --config 指定包含 relay 与 access_key 的 JSON 文件；接入密钥至少 32 个字符。")
	}
	return c, nil
}
