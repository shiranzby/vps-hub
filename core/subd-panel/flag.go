package main

import (
	"net/http"
	"strings"
)

const defaultSiteFlagCode = "UN"

func resolveSiteFlagCode() string {
	candidates := []string{cfg.SubscribeHost, cfg.NodeDomain}
	if len(cfg.Nodes) > 0 {
		candidates = append(candidates, cfg.Nodes[0].Name)
	}
	joined := strings.ToLower(strings.Join(candidates, " "))
	switch {
	case strings.Contains(joined, "sg") || strings.Contains(joined, "新加坡") || strings.Contains(joined, "singapore"):
		return "SG"
	case strings.Contains(joined, "hk") || strings.Contains(joined, "香港") || strings.Contains(joined, "hong kong"):
		return "HK"
	case strings.Contains(joined, "jp") || strings.Contains(joined, "日本") || strings.Contains(joined, "tokyo") || strings.Contains(joined, "japan"):
		return "JP"
	case strings.Contains(joined, "hz") || strings.Contains(joined, "杭州") || strings.Contains(joined, "china") || strings.Contains(joined, "中国") || strings.Contains(joined, ", cn"):
		return "CN"
	case strings.Contains(joined, "us") || strings.Contains(joined, "oregon") || strings.Contains(joined, "iowa") || strings.Contains(joined, "美国"):
		return "US"
	default:
		return defaultSiteFlagCode
	}
}

func siteFlagSVG(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "CN":
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#DE2910"/><polygon fill="#FFDE00" points="7,3.6 7.9,6.4 10.8,6.4 8.4,8.1 9.3,10.9 7,9.2 4.7,10.9 5.6,8.1 3.2,6.4 6.1,6.4"/><circle fill="#FFDE00" cx="12.6" cy="3.6" r="1"/><circle fill="#FFDE00" cx="14.4" cy="5.8" r="1"/><circle fill="#FFDE00" cx="14.4" cy="8.8" r="1"/><circle fill="#FFDE00" cx="12.6" cy="11" r="1"/></svg>`
	case "SG":
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><path d="M0 3a3 3 0 0 1 3-3h30a3 3 0 0 1 3 3v9H0V3z" fill="#EF3340"/><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/><circle cx="9.2" cy="6.2" r="4.1" fill="#FFFFFF"/><circle cx="10.8" cy="6.2" r="3.4" fill="#EF3340"/><circle cx="12.8" cy="4.4" r="0.7" fill="#FFFFFF"/><circle cx="14.6" cy="5.7" r="0.7" fill="#FFFFFF"/><circle cx="13.9" cy="7.8" r="0.7" fill="#FFFFFF"/><circle cx="11.7" cy="7.8" r="0.7" fill="#FFFFFF"/><circle cx="11.0" cy="5.7" r="0.7" fill="#FFFFFF"/></svg>`
	case "JP":
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.16)"/><circle cx="18" cy="12" r="6.2" fill="#BC002D"/></svg>`
	case "HK":
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#DE2910"/><g fill="#FFFFFF" transform="translate(18,12)"><circle r="1.4"/><ellipse cx="0" cy="-4.6" rx="1.7" ry="3.2"/><ellipse cx="4.4" cy="-1.4" rx="1.7" ry="3.2" transform="rotate(72 4.4 -1.4)"/><ellipse cx="2.7" cy="3.7" rx="1.7" ry="3.2" transform="rotate(144 2.7 3.7)"/><ellipse cx="-2.7" cy="3.7" rx="1.7" ry="3.2" transform="rotate(216 -2.7 3.7)"/><ellipse cx="-4.4" cy="-1.4" rx="1.7" ry="3.2" transform="rotate(288 -4.4 -1.4)"/></g></svg>`
	case "US":
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><g fill="#B22234"><rect y="0" width="36" height="2.4"/><rect y="4.8" width="36" height="2.4"/><rect y="9.6" width="36" height="2.4"/><rect y="14.4" width="36" height="2.4"/><rect y="19.2" width="36" height="2.4"/></g><rect width="15" height="12" rx="1" fill="#3C3B6E"/></svg>`
	default:
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#2563EB"/><circle cx="18" cy="12" r="7" fill="none" stroke="#FFFFFF" stroke-width="1.6"/><ellipse cx="18" cy="12" rx="3.5" ry="7" fill="none" stroke="#FFFFFF" stroke-width="1.3"/><line x1="11" y1="12" x2="25" y2="12" stroke="#FFFFFF" stroke-width="1.3"/></svg>`
	}
}

func brandFlagHTML() string {
	code := resolveSiteFlagCode()
	svg := siteFlagSVG(code)
	svg = strings.Replace(svg, `<svg `, `<svg style="width:22px;height:15px;border-radius:3px;vertical-align:-2px;margin-right:7px;flex-shrink:0;box-shadow:0 1px 2px rgba(0,0,0,0.12);" `, 1)
	return svg
}

func defaultRegionName() string {
	switch resolveSiteFlagCode() {
	case "SG":
		return "Singapore, SG"
	case "HK":
		return "Hong Kong, HK"
	case "CN":
		return "Hangzhou, CN"
	case "US":
		return "United States, US"
	case "JP":
		return "Japan, JP"
	default:
		return "Global"
	}
}

func faviconHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write([]byte(siteFlagSVG(resolveSiteFlagCode())))
}
