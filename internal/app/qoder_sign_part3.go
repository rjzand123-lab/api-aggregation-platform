// 本文件由 qoder_sign.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// QoderCosyHeaders 构造 COSY 鉴权头
//
// body 是最终要发出去的字节（已 Encode 的那份；GET 传空串）。
func QoderCosyHeaders(body []byte, rawURL string, c *QoderCredential) ([]HeaderKV, error) {
	uid := strings.TrimSpace(c.UID)
	token := strings.TrimSpace(c.Token)
	if uid == "" || token == "" {
		return nil, fmt.Errorf("qoder 凭据缺少 uid/token")
	}
	info, cosyKey, err := QoderEncryptIdentity(uid, token)
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	payloadJSON, err := json.Marshal(map[string]any{
		"version":     "v1",
		"requestId":   QoderUUID4(),
		"info":        info,
		"cosyVersion": QoderCosyVersion,
		"ideVersion":  "",
	})
	if err != nil {
		return nil, err
	}
	payloadB64 := base64.StdEncoding.EncodeToString(payloadJSON)
	sigPath := QoderSigPath(rawURL)
	sigInput := payloadB64 + "\n" + cosyKey + "\n" + ts + "\n" + string(body) + "\n" + sigPath
	sum := md5.Sum([]byte(sigInput))
	sig := hex.EncodeToString(sum[:])

	machineID := strings.TrimSpace(c.MachineID)
	if machineID == "" {
		machineID = QoderUUID4()
	}
	bodyHash := md5.Sum(body)

	return []HeaderKV{
		{"Authorization", "Bearer COSY." + payloadB64 + "." + sig},
		{"Cosy-Key", cosyKey},
		{"Cosy-User", uid},
		{"Cosy-Date", ts},
		{"Cosy-Version", QoderCosyVersion},
		{"Cosy-Machineid", machineID},
		{"Cosy-Machinetoken", machineID},
		{"Cosy-Machinetype", "5"},
		{"Cosy-Machineos", QoderMachineOS()},
		{"Cosy-Clienttype", QoderCosyClientType},
		{"Cosy-Clientip", "127.0.0.1"},
		{"Cosy-Bodyhash", hex.EncodeToString(bodyHash[:])},
		{"Cosy-Bodylength", strconv.Itoa(len(body))},
		{"Cosy-Sigpath", sigPath},
		{"Cosy-Data-Policy", QoderCosyDataPolicy},
		{"Cosy-Organization-Id", ""},
		{"Cosy-Organization-Tags", ""},
		{"Login-Version", "v2"},
		{"X-Request-Id", QoderUUID4()},
	}, nil
}
