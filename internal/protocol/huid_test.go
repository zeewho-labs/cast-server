package protocol

import (
	"errors"
	"testing"
)

func TestHUIDProofRoundTrip(t *testing.T) {
	key, err := GenerateHUIDKey()
	if err != nil {
		t.Fatalf("生成 RSA-1024 失败: %v", err)
	}
	if bits := key.N.BitLen(); bits != HUIDKeyBits {
		t.Fatalf("密钥长度 %d，期望 1024", bits)
	}

	pub, err := EncodePublicKey(key)
	if err != nil {
		t.Fatalf("编码 pubkey 失败: %v", err)
	}
	const huid = "HU-ZEEHO-AE5-0001"
	proof, err := SignHUID(key, huid)
	if err != nil {
		t.Fatalf("私钥加密 HUID 失败: %v", err)
	}
	if err := VerifyEncryptedHUID(pub, proof, huid); err != nil {
		t.Fatalf("公钥解密校验应通过: %v", err)
	}
	if err := VerifyEncryptedHUID(pub, proof, "HU-OTHER"); err == nil {
		t.Fatal("HUID 不匹配时必须校验失败")
	}
}

func TestVerifyEncryptedHUIDRejectsMalformedInput(t *testing.T) {
	if err := VerifyEncryptedHUID("", "", "HU-1"); !errors.Is(err, ErrNoHUIDProof) {
		t.Fatalf("缺少证明材料应报 ErrNoHUIDProof，实际 %v", err)
	}
	if err := VerifyEncryptedHUID("not-base64!!", "AAAA", "HU-1"); err == nil {
		t.Fatal("非法 Base64 pubkey 应报错")
	}
	key, _ := GenerateHUIDKey()
	pub, _ := EncodePublicKey(key)
	if err := VerifyEncryptedHUID(pub, "not-base64!!", "HU-1"); err == nil {
		t.Fatal("非法 Base64 encryptedHUID 应报错")
	}
}

func TestVerifyEncryptedHUIDRejectsWrongKey(t *testing.T) {
	signer, _ := GenerateHUIDKey()
	other, _ := GenerateHUIDKey()
	otherPub, _ := EncodePublicKey(other)
	proof, _ := SignHUID(signer, "HU-1")
	if err := VerifyEncryptedHUID(otherPub, proof, "HU-1"); err == nil {
		t.Fatal("用别人的公钥解密应失败")
	}
}
