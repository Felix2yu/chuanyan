package bridge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 出站 Webhook 签名约定：
//   - X-Chuanyan-Timestamp：投递时刻的 Unix 秒。
//   - X-Chuanyan-Signature：sha256=<hex>，HMAC-SHA256(secret, timestamp+"."+body)。
//
// secret 是规则配置的 UTF-8 字符串密钥；body 是实际发送的原始 JSON 字节。
const (
	SignatureHeader = "X-Chuanyan-Signature"
	TimestampHeader = "X-Chuanyan-Timestamp"
	signaturePrefix = "sha256="

	// DefaultClockSkew 是验签方推荐容忍的时钟偏移。
	DefaultClockSkew = 5 * time.Minute
)

// signBody 按约定计算签名头值。
func signBody(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return signaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhookSignature 是给接收端参考的验签实现：校验头格式、时钟偏移与 HMAC。
// skew <= 0 时使用 DefaultClockSkew。
func VerifyWebhookSignature(secret, signature, timestamp string, body []byte, now time.Time, skew time.Duration) error {
	if signature == "" || timestamp == "" {
		return errors.New("缺少签名或时间戳请求头")
	}
	if !strings.HasPrefix(signature, signaturePrefix) {
		return errors.New("签名格式无效")
	}
	supplied, err := hex.DecodeString(strings.TrimPrefix(signature, signaturePrefix))
	if err != nil || len(supplied) != sha256.Size {
		return errors.New("签名摘要无效")
	}
	issued, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("时间戳格式无效")
	}
	if skew <= 0 {
		skew = DefaultClockSkew
	}
	delta := now.Unix() - issued
	if delta < 0 {
		delta = -delta
	}
	if delta > int64(skew/time.Second) {
		return errors.New("时间戳超出允许偏移")
	}
	expected, err := hex.DecodeString(strings.TrimPrefix(signBody(secret, issued, body), signaturePrefix))
	if err != nil {
		return fmt.Errorf("计算签名失败: %w", err)
	}
	if !hmac.Equal(supplied, expected) {
		return errors.New("签名不匹配")
	}
	return nil
}
