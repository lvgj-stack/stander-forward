package console

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/mojocn/base64Captcha"
)

// 验证码存在进程内存里，控制面只能单副本运行（本来也是，见 k8s-deploy 仓库 stander/stander-controller.yaml）。
var captchaStore = base64Captcha.DefaultMemStore

var captchaDriver = &base64Captcha.DriverString{
	Length:          4,
	Height:          40,
	Width:           120,
	ShowLineOptions: base64Captcha.OptionShowHollowLine,
	Source:          "1234567890qwertyuioplkjhgfdsazxcvbnm",
}

func newCaptcha() (id string, mime string, img []byte, err error) {
	id, b64s, err := base64Captcha.NewCaptcha(captchaDriver, captchaStore).Generate()
	if err != nil {
		return "", "", nil, err
	}
	// b64s 形如 "data:image/png;base64,xxxx"
	head, data, ok := strings.Cut(b64s, ",")
	if !ok {
		return "", "", nil, errors.New("生成验证码失败")
	}
	img, err = base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", "", nil, err
	}
	return id, strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64"), img, nil
}

func verifyCaptcha(id, answer string) bool {
	// 库对不存在的 id 返回空串，空答案会和它相等，必须先拦掉
	return id != "" && answer != "" && captchaStore.Verify(id, strings.ToLower(answer), true)
}

// captcha 返回验证码图片，验证码 id 放在响应头 X-Captcha-Id 中（无状态，不依赖 cookie）。
func captcha(_ context.Context, c *app.RequestContext) {
	id, mime, img, err := newCaptcha()
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	c.Header("X-Captcha-Id", id)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, mime, img)
}
