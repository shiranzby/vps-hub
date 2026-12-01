package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net"
	"os"
	"strings"
	"time"
)

const sourceGeoPath = "/var/lib/agentstats/source-geo.json"

type sourceGeo struct {
	Status   string `json:"status"`
	Country  string `json:"country"`
	Region   string `json:"region"`
	City     string `json:"city"`
	ASN      string `json:"asn"`
	ISP      string `json:"isp"`
	Org      string `json:"org"`
	Timezone string `json:"timezone"`
	Provider string `json:"provider"`
	Updated  string `json:"updated"`
	Error    string `json:"error"`
}
type sourceGeoCache struct {
	Entries map[string]sourceGeo `json:"entries"`
}

func loadSourceGeo() sourceGeoCache {
	cache := sourceGeoCache{Entries: map[string]sourceGeo{}}
	if raw, err := os.ReadFile(sourceGeoPath); err == nil {
		_ = json.Unmarshal(raw, &cache)
	}
	return cache
}
func sourceAddressFamily(address string) string {
	ip := net.ParseIP(address)
	if ip == nil {
		return "来源格式未知"
	}
	if ip.To4() != nil {
		return "IPv4"
	}
	return "IPv6"
}
func sourceNetwork(address string, geo sourceGeo) string {
	ip := net.ParseIP(address)
	if ip == nil {
		return "未识别"
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return "本机 / 私有网络"
	}
	parts := []string{}
	if geo.ISP != "" {
		parts = append(parts, geoLabelZH(geo.ISP, geoNetworkZH))
	} else if geo.Org != "" {
		parts = append(parts, geoLabelZH(geo.Org, geoNetworkZH))
	}
	if geo.ASN != "" {
		parts = append(parts, geo.ASN)
	}
	if len(parts) == 0 {
		return "待查询"
	}
	return strings.Join(parts, " · ")
}
func sourceGeoHTML(address string, geo sourceGeo) string {
	ip := net.ParseIP(address)
	if ip == nil {
		return `<span class="h-sub">无法识别来源地址</span>`
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return `<span class="h-sub">本机 / 私有地址，无公网地理定位</span>`
	}
	if geo.Status != "ok" {
		text := "尚未查询，等待后台缓存"
		if geo.Status == "error" {
			text = "查询暂不可用，后台稍后重试"
		}
		return `<span class="h-sub">` + text + `</span>`
	}
	place := geoPlaceZH(geo)
	if place == "" {
		place = "数据库未提供地区"
	}
	updated := "更新时间未知"
	stale := ""
	if t, ok := parseBJ(geo.Updated); ok {
		updated = t.Format("01-02 15:04")
		if time.Since(t) > 7*24*time.Hour {
			stale = " · 缓存待更新"
		}
	}
	if geo.Error != "" {
		stale = " · 查询暂失败，沿用缓存"
	}
	detail := []string{"来源：" + geo.Provider, "精度：IP归属地估计，非设备实时定位"}
	if original := geoOriginalPlace(geo); original != "" {
		detail = append(detail, "地区原文："+original)
	}
	if geo.ISP != "" {
		detail = append(detail, "运营商原文："+geo.ISP)
	}
	if geo.Org != "" {
		detail = append(detail, "网络组织："+geoLabelZH(geo.Org, geoNetworkZH))
		if geoLabelZH(geo.Org, geoNetworkZH) != geo.Org {
			detail = append(detail, "组织原文："+geo.Org)
		}
	}
	if geo.Timezone != "" {
		detail = append(detail, "归属时区："+geo.Timezone)
	}
	return fmt.Sprintf(`<span>%s</span><small class="source-meta">%s%s</small><details class="source-detail"><summary>归属说明</summary><p>%s</p></details>`, html.EscapeString(place), html.EscapeString(updated), stale, html.EscapeString(strings.Join(detail, "；")))
}
