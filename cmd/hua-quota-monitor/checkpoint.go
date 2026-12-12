//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	checkpointLifetime     = 30 * 24 * time.Hour
	checkpointLimit        = 1024
	checkpointSummaryLimit = 64 << 10
)

// 同一加密摘要可能出现在不同会话。归属索引用 HMAC，不保留原生密文。
type checkpointStore struct {
	mu        sync.Mutex
	path      string
	owners    map[string]checkpointRecord
	memoryKey []byte
}

type checkpointRecord struct {
	gatewayRoute
	Summary []byte `json:"summary,omitempty"`
}

type checkpointItem struct {
	Type   string `json:"type"`
	Sealed string `json:"encrypted_content"`
}

func checkpointSeals(items []checkpointItem) []string {
	var seals []string
	for _, item := range items {
		switch item.Type {
		case "compaction", "compaction_summary", "context_compaction":
			if item.Sealed != "" {
				seals = append(seals, item.Sealed)
			}
		}
	}
	return seals
}

func mayHaveCheckpoint(body []byte) bool {
	return bytes.Contains(body, []byte("compaction")) && bytes.Contains(body, []byte(`"encrypted_content"`))
}

func sealedCheckpoints(body []byte) []string {
	if !mayHaveCheckpoint(body) {
		return nil
	}
	var req struct{ Input []checkpointItem }
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	return checkpointSeals(req.Input)
}

func sealedOutputs(body []byte) []string {
	if !mayHaveCheckpoint(body) {
		return nil
	}
	var resp struct{ Output []checkpointItem }
	if json.Unmarshal(body, &resp) != nil {
		return nil
	}
	return checkpointSeals(resp.Output)
}

func (g *modelGateway) checkpointHash(seal string) string {
	return g.accountHash("checkpoint\x00" + seal)
}

func (g *modelGateway) loadCheckpoints(path string) error {
	store := &g.checkpoints
	store.path = path
	if path == "" {
		return nil
	}
	data, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var entries map[string]checkpointRecord
	if json.Unmarshal(data, &entries) != nil || entries == nil || len(entries) > checkpointLimit {
		return errors.New("摘要归属记录损坏，请检查 gateway-checkpoints.json")
	}
	now := time.Now()
	for key, entry := range entries {
		k, keyErr := hex.DecodeString(key)
		v, valueErr := hex.DecodeString(entry.Account)
		if keyErr != nil || valueErr != nil || len(k) != sha256.Size || len(v) != sha256.Size || entry.Seen.IsZero() || entry.Replay || len(entry.Summary) > checkpointSummaryLimit+28 {
			return errors.New("摘要归属记录格式无效，请检查 gateway-checkpoints.json")
		}
		if now.Sub(entry.Seen) >= checkpointLifetime || entry.Seen.After(now) {
			delete(entries, key)
		}
	}
	store.owners = entries
	return nil
}

var errCheckpointConflict = errors.New("加密摘要归属多个账号，无法安全续接")

func (g *modelGateway) checkpointOwner(body []byte) (gatewayRoute, error) {
	seals := sealedCheckpoints(body)
	if len(seals) == 0 {
		return gatewayRoute{}, nil
	}
	store := &g.checkpoints
	store.mu.Lock()
	defer store.mu.Unlock()
	var owner gatewayRoute
	now := time.Now()
	for _, seal := range seals {
		entry := store.owners[g.checkpointHash(seal)]
		if now.Sub(entry.Seen) >= checkpointLifetime || entry.Seen.After(now) {
			if len(seals) > 1 {
				return gatewayRoute{}, errCheckpointConflict
			}
			continue
		}
		if owner.Account != "" && owner.Account != entry.Account {
			return gatewayRoute{}, errCheckpointConflict
		}
		owner = entry.gatewayRoute
	}
	return owner, nil
}

func (g *modelGateway) rememberCheckpoints(response []byte, id string) error {
	seals := sealedOutputs(response)
	if len(seals) == 0 {
		return nil
	}
	if id == "" || len(seals) > checkpointLimit {
		return errors.New("摘要归属账号为空或摘要数量超限")
	}
	keys := make([]string, len(seals))
	for i, seal := range seals {
		keys[i] = g.checkpointHash(seal)
	}
	return g.saveCheckpoints(keys, id, nil)
}

func (g *modelGateway) saveSummary(seal, id string, message []byte) error {
	if seal == "" || id == "" || len(message) > checkpointSummaryLimit || !json.Valid(message) {
		return errors.New("摘要或归属无效，摘要最大为 64 KiB")
	}
	return g.saveCheckpoints([]string{g.checkpointHash(seal)}, id, message)
}

func (g *modelGateway) saveCheckpoints(keys []string, id string, message []byte) error {
	store := &g.checkpoints
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.owners == nil {
		store.owners = make(map[string]checkpointRecord)
	}
	now := time.Now()
	for key, entry := range store.owners {
		if now.Sub(entry.Seen) >= checkpointLifetime || entry.Seen.After(now) {
			delete(store.owners, key)
		}
	}
	owner := gatewayRoute{Account: g.accountHash(id), Seen: now}
	for _, key := range keys {
		if prev, ok := store.owners[key]; ok && prev.Account != owner.Account {
			return errCheckpointConflict
		}
	}
	var encrypted []byte
	if message != nil {
		aead, err := store.summaryCipher(true)
		if err != nil {
			return err
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		encrypted = aead.Seal(nonce, nonce, message, []byte(keys[0]))
	}
	for _, key := range keys {
		entry := store.owners[key]
		entry.gatewayRoute = owner
		if encrypted != nil {
			entry.Summary = encrypted
		}
		store.owners[key] = entry
	}
	for len(store.owners) > checkpointLimit {
		var oldest string
		for k, entry := range store.owners {
			if oldest == "" || entry.Seen.Before(store.owners[oldest].Seen) {
				oldest = k
			}
		}
		delete(store.owners, oldest)
	}
	if store.path == "" {
		return nil
	}
	data, err := json.Marshal(store.owners)
	if err != nil {
		return err
	}
	return writePrivate(store.path, data)
}

func (g *modelGateway) readSummary(seal string) ([]byte, error) {
	key := g.checkpointHash(seal)
	store := &g.checkpoints
	store.mu.Lock()
	defer store.mu.Unlock()
	entry := store.owners[key]
	now := time.Now()
	if len(entry.Summary) == 0 || now.Sub(entry.Seen) >= checkpointLifetime || entry.Seen.After(now) {
		return nil, nil
	}
	aead, err := store.summaryCipher(false)
	if err != nil {
		return nil, err
	}
	n := aead.NonceSize()
	if len(entry.Summary) < n+aead.Overhead() {
		return nil, errors.New("本地摘要记录不完整")
	}
	return aead.Open(nil, entry.Summary[:n], entry.Summary[n:], []byte(key))
}

// 持有 store.mu 时调用。已有摘要但密钥丢失时，不能创建新密钥覆盖旧摘要。
func (store *checkpointStore) summaryCipher(create bool) (cipher.AEAD, error) {
	key := store.memoryKey
	var path string
	if store.path != "" {
		path = filepath.Join(filepath.Dir(store.path), "gateway-summary.key")
		var err error
		key, err = readRegular(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if key == nil {
		for _, entry := range store.owners {
			if len(entry.Summary) > 0 {
				create = false
				break
			}
		}
		if !create {
			return nil, errors.New("本地摘要密钥丢失，请检查 gateway-summary.key")
		}
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if path == "" {
			store.memoryKey = key
		} else {
			if err := createGatewayFile(path, key); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			var err error
			key, err = readRegular(path)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(key) != 32 {
		return nil, errors.New("本地摘要密钥格式无效，请检查 gateway-summary.key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
