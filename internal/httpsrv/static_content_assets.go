// 骨架标签（script/link）的识别与去重（static_content_merge.go 按职责拆分）。
//
// 为什么单独一个文件：static_content_merge.go 加到 216 行，超过 200 目标线。
// 拆分依据是职责——这里只回答「哪些标签是骨架、两个标签是不是同一资源」，
// 与「正文怎么替换、布局怎么保留」是两件可以独立测试的事。
package httpsrv

import "strings"

// assetTags 取出所有骨架标签（script/link）原文
func assetTags(s string) []string {
	return reAssetTag.FindAllString(s, -1)
}

// missingAssets 返回 candidates 中尚未出现在 existing 里的标签
//
// 去重键是**去掉查询串的资源路径**，不是完整 URL：同一资源可能带不同 ?v=，
// 那是同一资源的两个版本，重复加载会让脚本执行两次（实测被测试抓到：
// 按完整 URL 比较时 b.js?v=1 与 b.js?v=999 被当成两个资源都加载了）。
//
// 版本号以文件为准：调用方先传文件的标签作 existing，库里的旧版本自然被跳过。
func missingAssets(candidates, existing []string) []string {
	seen := make(map[string]bool, len(existing))
	for _, e := range existing {
		if ref := assetRef(e); ref != "" {
			seen[assetPath(ref)] = true
		}
	}
	var out []string
	for _, c := range candidates {
		ref := assetRef(c)
		if ref == "" {
			continue
		}
		p := assetPath(ref)
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, c)
	}
	return out
}

// assetPath 去掉查询串与锚点，得到资源路径（仅用于去重比较）
func assetPath(ref string) string {
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		return ref[:i]
	}
	return ref
}

// assetRef 取标签的资源引用（src/href）；取不到返回空串
//
// 三种写法都要认：双引号、单引号、无引号。取不到（如内联 script）返回空串，
// 调用方据此跳过——内联脚本没有可比的引用，去重会让它被误删。
func assetRef(tag string) string {
	lower := strings.ToLower(tag)
	for _, attr := range []string{"src=", "href="} {
		i := strings.Index(lower, attr)
		if i < 0 {
			continue
		}
		rest := tag[i+len(attr):]
		if rest == "" {
			continue
		}
		q := rest[0]
		if q != '"' && q != '\'' {
			// 无引号属性：取到空白或标签结束为止
			end := strings.IndexAny(rest, " \t\r\n>")
			if end < 0 {
				return rest
			}
			return rest[:end]
		}
		end := strings.IndexByte(rest[1:], q)
		if end < 0 {
			return ""
		}
		return rest[1 : 1+end]
	}
	return ""
}
