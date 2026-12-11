package bridge

import (
	"strings"
	"testing"
	"time"
)

func TestSignAndVerifySignature(t *testing.T) {
	secret := "a-32-character-signing-secret-key"
	body := []byte(`{"id":"m1","message":"警报"}`)
	now := time.Unix(1_765_000_000, 0)

	header := signBody(secret, now.Unix(), body)
	if !strings.HasPrefix(header, signaturePrefix) {
		t.Fatalf("签名头格式 = %q", header)
	}
	parts := strings.SplitN(header, "=", 2)
	if len(parts) != 2 || len(parts[1]) != 64 {
		t.Fatalf("签名摘要长度异常: %q", header)
	}
	if err := VerifyWebhookSignature(secret, header, "1765000000", body, now, 0); err != nil {
		t.Fatalf("正确签名验签失败: %v", err)
	}
	if err := VerifyWebhookSignature(secret, header, "1765000000", body, now.Add(4*time.Minute), 0); err != nil {
		t.Fatalf("容差内验签失败: %v", err)
	}

	cases := []struct {
		name      string
		secret    string
		signature string
		timestamp string
		body      []byte
		now       time.Time
	}{
		{"错误密钥", "another-32-character-secret-key", header, "1765000000", body, now},
		{"篡改正文", secret, header, "1765000000", []byte(`{"id":"m2"}`), now},
		{"偏移超限", secret, header, "1765000000", body, now.Add(10 * time.Minute)},
		{"无效时间戳", secret, header, "not-a-number", body, now},
		{"缺失签名", secret, "", "1765000000", body, now},
		{"缺少前缀", secret, strings.TrimPrefix(header, signaturePrefix), "1765000000", body, now},
		{"无效摘要", secret, signaturePrefix + "zz", "1765000000", body, now},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := VerifyWebhookSignature(tc.secret, tc.signature, tc.timestamp, tc.body, tc.now, 0); err == nil {
				t.Fatal("异常签名未被拒绝")
			}
		})
	}
}
