package protocol

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
)

// HUIDKeyBits 是手机侧生成的 RSA 密钥长度（docs/projection-protocol.md §5.1.3）。
const HUIDKeyBits = 1024

// ErrNoHUIDProof 表示 clientInfo 应答没有带 pubkey/encryptedHUID。
var ErrNoHUIDProof = errors.New("protocol: clientInfo 应答缺少 pubkey 或 encryptedHUID")

// GenerateHUIDKey 生成手机侧用于 HUID 证明的 RSA-1024 密钥对。
func GenerateHUIDKey() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, HUIDKeyBits)
}

// EncodePublicKey 输出 Base64(X509 SubjectPublicKeyInfo)，即 clientInfo 里的 pubkey。
func EncodePublicKey(key *rsa.PrivateKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", fmt.Errorf("protocol: 编码公钥: %w", err)
	}
	return base64.StdEncoding.EncodeToString(der), nil
}

// SignHUID 生成 encryptedHUID = Base64(RSA_private_encrypt(UTF8(HUID), PKCS1Padding))。
//
// Java 侧是 Cipher("RSA/ECB/PKCS1Padding", ENCRYPT_MODE, privateKey)，即 PKCS#1 v1.5
// block type 1。Go 里等价写法是 SignPKCS1v15 传 crypto.Hash(0)：hash 为 0 时不加
// DigestInfo 前缀，直接对原文做 type-1 填充后模幂，与私钥加密完全一致。
func SignHUID(key *rsa.PrivateKey, huid string) (string, error) {
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.Hash(0), []byte(huid))
	if err != nil {
		return "", fmt.Errorf("protocol: 私钥加密 HUID: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyEncryptedHUID 用手机下发的 pubkey 公钥解密 encryptedHUID 并比对 HUID。
//
// 这就是文档 §5.1.3 第 4 步的「公钥解密验签式」校验：证明对端持有与 pubkey
// 配对的私钥，且它加密的明文正是本车机下发的 HUID。
func VerifyEncryptedHUID(pubKeyB64, encryptedHUIDB64, huid string) error {
	if pubKeyB64 == "" || encryptedHUIDB64 == "" {
		return ErrNoHUIDProof
	}
	der, err := base64.StdEncoding.DecodeString(pubKeyB64)
	if err != nil {
		return fmt.Errorf("protocol: pubkey 不是合法 Base64: %w", err)
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return fmt.Errorf("protocol: pubkey 不是 X509 SubjectPublicKeyInfo: %w", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return fmt.Errorf("protocol: pubkey 类型 %T 不是 RSA", parsed)
	}
	proof, err := base64.StdEncoding.DecodeString(encryptedHUIDB64)
	if err != nil {
		return fmt.Errorf("protocol: encryptedHUID 不是合法 Base64: %w", err)
	}
	if err := rsa.VerifyPKCS1v15(pub, crypto.Hash(0), []byte(huid), proof); err != nil {
		return fmt.Errorf("protocol: HUID 证明校验失败（keyBits=%d）: %w", pub.N.BitLen(), err)
	}
	return nil
}
