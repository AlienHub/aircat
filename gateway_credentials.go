package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
)

type upstreamKeychain interface {
	add(account, key string) error
	get(account string) (string, error)
	remove(account string) error
}

type gatewayInput struct {
	gatewayConnection
	AuthMode string  `json:"auth_mode,omitempty"`
	APIKey   *string `json:"api_key,omitempty"`
}

func (g *mcpGateway) keyAccount(c gatewayConnection) string {
	// The data directory, connection and exact URL bind the key to one upstream.
	return fmt.Sprintf("%s-%x", c.ID, sha256.Sum256([]byte(g.filename+"\x00"+c.ID+"\x00"+c.URL+"\x00"+c.KeychainRef)))
}

func validKeychainRef(ref string) bool {
	data, err := hex.DecodeString(ref)
	return err == nil && len(data) == 16
}

func (g *mcpGateway) upstreamToken(c gatewayConnection) (string, error) {
	if c.KeychainRef != "" {
		if g.keychain == nil {
			return "", errors.New("此网关无法访问 macOS 钥匙串")
		}
		return g.keychain.get(g.keyAccount(c))
	}
	if c.TokenEnv == "" {
		return "", nil
	}
	token := os.Getenv(c.TokenEnv)
	if token == "" {
		return "", fmt.Errorf("upstream credential %s is missing", c.TokenEnv)
	}
	return token, nil
}

func (g *mcpGateway) prepareUpstream(input gatewayInput, previous gatewayConnection) (gatewayConnection, error) {
	c := input.gatewayConnection
	if c.KeychainRef != "" {
		return c, errors.New("钥匙串引用由 AirCat 管理")
	}
	switch input.AuthMode {
	case "":
		// Older clients can edit settings without clearing a Keychain credential.
		c.KeychainRef = previous.KeychainRef
		if c.KeychainRef != "" {
			c.TokenEnv = ""
		}
	case "keychain":
		c.KeychainRef = previous.KeychainRef
		c.TokenEnv = ""
		if input.APIKey == nil && c.KeychainRef == "" {
			return c, errors.New("请输入上游 API Key")
		}
	case "environment":
		if c.TokenEnv == "" {
			return c, errors.New("请输入环境变量名")
		}
	case "none":
		c.TokenEnv = ""
	default:
		return c, errors.New("不支持的 MCP 认证方式")
	}
	if input.APIKey != nil {
		if input.AuthMode != "keychain" || !validAPIKey(*input.APIKey) {
			return c, errors.New("请输入有效的 API Key，最多 4096 个字符")
		}
	} else if c.KeychainRef != "" && c.URL != previous.URL {
		return c, errors.New("上游 URL 已变更，请为新地址重新输入 API Key")
	}
	return c, validateGatewayConnection(c)
}

func validAPIKey(key string) bool {
	if len(key) == 0 || len(key) > 4096 {
		return false
	}
	for _, char := range key {
		if char < '!' || char > '~' {
			return false
		}
	}
	return true
}

func (g *mcpGateway) previousConnection(id string) gatewayConnection {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if binding := g.bindings[id]; binding != nil {
		return binding.Connection
	}
	return gatewayConnection{}
}

func (g *mcpGateway) saveUpstream(c, previous gatewayConnection, key *string) error {
	if key != nil {
		var reference [16]byte
		if _, err := rand.Read(reference[:]); err != nil {
			return errors.New("无法创建钥匙串引用")
		}
		c.KeychainRef = hex.EncodeToString(reference[:])
		if err := g.keychain.add(g.keyAccount(c), *key); err != nil {
			return err
		}
	}
	removeNew := func(cause error) error {
		if key != nil {
			return errors.Join(cause, g.keychain.remove(g.keyAccount(c)))
		}
		return cause
	}
	if err := g.save(c); err != nil {
		return removeNew(err)
	}
	if previous.KeychainRef != "" && previous.KeychainRef != c.KeychainRef {
		if err := g.keychain.remove(g.keyAccount(previous)); err != nil {
			return removeNew(errors.Join(err, g.save(previous)))
		}
	}
	return nil
}
