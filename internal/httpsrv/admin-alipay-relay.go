// 支付宝后台探测路由：验证 API Key 并返回模型与厂商清单。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"net/http"
	"strings"
)

// maskAlipayKey 日志脱敏：只保留前 4 位与长度，绝不输出明文 Key。
func maskAlipayKey(key string) string {
	if len(key) <= 4 {
		return "****"
	}
	return key[:4] + "****"
}

// adminRelayProvidersAlipayProbe 验证支付宝 API Key 并拉模型/厂商目录（?route=alipay_probe）。
func (s *Server) adminRelayProvidersAlipayProbe(w http.ResponseWriter, r *http.Request) {
	body, berr := decodeJSONBody(r)
	if berr != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain := strings.TrimSpace(strOf(body, "credential"))
	if plain == "" {
		plain = strings.TrimSpace(firstOf(body, "api_key", "apiKey"))
	}
	cred := app.AlipayParseCredential(plain)
	if cred == nil {
		apiErr(w, "支付宝 API Key 格式不正确：请填写控制台签发的 Key，或粘贴 {\"apiKey\":\"...\"} JSON", 400)
		return
	}
	if ok, errMsg := s.App.AlipayProbeKey(cred.APIKey); !ok {
		log.Printf("alipay_probe failed key=%s err=%s", maskAlipayKey(cred.APIKey), errMsg)
		apiErr(w, "支付宝 API Key 验证失败："+errMsg, 400)
		return
	}
	items, url, err := s.App.AlipayFetchCatalog()
	if err != nil {
		apiErr(w, "支付宝模型目录拉取失败："+err.Error(), 400)
		return
	}
	models := make([]string, 0, len(items))
	providerMap := make(map[string]any, len(items))
	for _, it := range items {
		models = append(models, it.ID)
		names := make([]string, 0, len(it.Providers))
		for _, p := range it.Providers {
			if p.ProviderName != "" {
				names = append(names, p.ProviderName)
			}
		}
		providerMap[it.ID] = names
	}
	apiOK(w, map[string]any{
		"models":    models,
		"items":     items,
		"providers": providerMap,
		"url":       url,
	})
}

// adminRelayProvidersAlipayProviders 返回支付宝公开厂商列表（?route=alipay_providers）。
func (s *Server) adminRelayProvidersAlipayProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.AlipayProviderChoices()
	if err != nil {
		apiErr(w, "支付宝厂商列表拉取失败："+err.Error(), 400)
		return
	}
	apiOK(w, map[string]any{"providers": list})
}
