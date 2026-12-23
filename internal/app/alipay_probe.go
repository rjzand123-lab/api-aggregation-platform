// 支付宝模型目录探测：公开 page-list 带厂商清单，后台模型列表需展示厂商。
package app

import "strings"

func (a *App) probeAlipayModels(src map[string]any) ProbeResult {
	items, url, err := a.AlipayFetchCatalog()
	if err != nil {
		return ProbeResult{Message: "支付宝模型目录拉取失败：" + err.Error(), URL: url}
	}
	ids := make([]string, 0, len(items))
	pitems := make([]ProbeModelItem, 0, len(items))
	sid := intOf(src, "id")
	for _, it := range items {
		ids = append(ids, it.ID)
		names := make([]string, 0, len(it.Providers))
		for _, p := range it.Providers {
			if p.ProviderName != "" {
				names = append(names, p.ProviderName)
			}
		}
		pitems = append(pitems, ProbeModelItem{
			ID: it.ID, Name: it.Name, Note: "厂商: " + strings.Join(names, " / "), Providers: names,
		})
		if sid > 0 && (it.ContextLen > 0 || it.MaxTokens > 0) {
			a.AutoFillModelLengthIfEmpty(sid, it.ID, it.ContextLen)
		}
	}
	return ProbeResult{OK: true, Models: ids, Items: pitems, URL: url}
}
// ProbeAlipayCatalog 拉取支付宝公开模型/厂商目录（只读，不依赖源或密钥）。
func (a *App) ProbeAlipayCatalog() ProbeResult {
	items, url, err := a.AlipayFetchCatalog()
	if err != nil {
		return ProbeResult{Message: "支付宝模型目录拉取失败：" + err.Error(), URL: url}
	}
	models := make([]string, 0, len(items))
	pitems := make([]ProbeModelItem, 0, len(items))
	for _, it := range items {
		models = append(models, it.ID)
		names := make([]string, 0, len(it.Providers))
		for _, p := range it.Providers {
			if p.ProviderName != "" {
				names = append(names, p.ProviderName)
			}
		}
		pitems = append(pitems, ProbeModelItem{ID: it.ID, Name: it.Name, Note: "厂商: " + strings.Join(names, " / "), Providers: names})
	}
	return ProbeResult{OK: true, Models: models, Items: pitems, URL: url}
}
