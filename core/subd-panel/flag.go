package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const defaultSiteFlagCode = "UN"

type siteRegionSpec struct {
	code       string
	regionName string
	hostTokens []string // 仅作为子域前缀或品牌首词时匹配的短码（避免与英文常用词冲突）
	tokens     []string // 词边界匹配的安全短码
	phrases    []string // 子串匹配的中文/英文地区名或云厂商可用区名
	svg        string
}

var siteRegions = []siteRegionSpec{
	{
		code:       "TW",
		regionName: "Taiwan, TW",
		hostTokens: []string{"tw", "tpe", "twn"},
		tokens:     []string{"tw", "tpe", "twn"},
		phrases:    []string{"台湾", "臺灣", "台北", "臺北", "彰化", "taiwan", "taipei", "changhua", "asia-east1"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FE0000"/><path d="M0 3a3 3 0 0 1 3-3h15v12H0V3z" fill="#000095"/><g transform="translate(9,6)"><g fill="#FFFFFF"><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(30)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(60)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(90)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(120)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(150)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(180)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(210)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(240)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(270)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(300)"/><polygon points="0,-4.4 0.7,-1.9 -0.7,-1.9" transform="rotate(330)"/></g><circle r="2.2" fill="#000095"/><circle r="1.7" fill="#FFFFFF"/></g></svg>`,
	},
	{
		code:       "HK",
		regionName: "Hong Kong, HK",
		hostTokens: []string{"hk", "hkg"},
		tokens:     []string{"hk", "hkg"},
		phrases:    []string{"香港", "hong kong", "hongkong", "asia-east2"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#DE2910"/><g fill="#FFFFFF" transform="translate(18,12)"><circle r="1.4"/><ellipse cx="0" cy="-4.6" rx="1.7" ry="3.2"/><ellipse cx="4.4" cy="-1.4" rx="1.7" ry="3.2" transform="rotate(72 4.4 -1.4)"/><ellipse cx="2.7" cy="3.7" rx="1.7" ry="3.2" transform="rotate(144 2.7 3.7)"/><ellipse cx="-2.7" cy="3.7" rx="1.7" ry="3.2" transform="rotate(216 -2.7 3.7)"/><ellipse cx="-4.4" cy="-1.4" rx="1.7" ry="3.2" transform="rotate(288 -4.4 -1.4)"/></g></svg>`,
	},
	{
		code:       "MO",
		regionName: "Macau, MO",
		hostTokens: []string{"mo", "mac", "mfm"},
		tokens:     []string{"mfm"},
		phrases:    []string{"澳门", "澳門", "macau", "macao"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#00785E"/><g fill="#FFDE00"><circle cx="18" cy="5.2" r="1.3"/><circle cx="13.8" cy="6.6" r="0.8"/><circle cx="22.2" cy="6.6" r="0.8"/><circle cx="11.4" cy="9.2" r="0.8"/><circle cx="24.6" cy="9.2" r="0.8"/></g><g fill="#FFFFFF"><ellipse cx="18" cy="12.2" rx="2.1" ry="4.2"/><ellipse cx="14.5" cy="13.2" rx="1.8" ry="3.4" transform="rotate(-32 14.5 13.2)"/><ellipse cx="21.5" cy="13.2" rx="1.8" ry="3.4" transform="rotate(32 21.5 13.2)"/><rect x="11" y="16.8" width="14" height="1.4" rx="0.7"/><rect x="13" y="19" width="10" height="1.2" rx="0.6"/></g></svg>`,
	},
	{
		code:       "SG",
		regionName: "Singapore, SG",
		hostTokens: []string{"sg", "sin", "sgp"},
		tokens:     []string{"sg", "sin", "sgp"},
		phrases:    []string{"新加坡", "狮城", "獅城", "singapore", "asia-southeast1"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><path d="M0 3a3 3 0 0 1 3-3h30a3 3 0 0 1 3 3v9H0V3z" fill="#EF3340"/><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/><circle cx="9.2" cy="6.2" r="4.1" fill="#FFFFFF"/><circle cx="10.8" cy="6.2" r="3.4" fill="#EF3340"/><circle cx="12.8" cy="4.4" r="0.7" fill="#FFFFFF"/><circle cx="14.6" cy="5.7" r="0.7" fill="#FFFFFF"/><circle cx="13.9" cy="7.8" r="0.7" fill="#FFFFFF"/><circle cx="11.7" cy="7.8" r="0.7" fill="#FFFFFF"/><circle cx="11.0" cy="5.7" r="0.7" fill="#FFFFFF"/></svg>`,
	},
	{
		code:       "JP",
		regionName: "Japan, JP",
		hostTokens: []string{"jp", "jpn", "tyo", "nrt", "osa", "kix"},
		tokens:     []string{"jp", "jpn", "tyo", "nrt", "osa", "kix"},
		phrases:    []string{"日本", "东京", "東京", "大阪", "tokyo", "osaka", "japan", "asia-northeast1", "asia-northeast2"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.16)"/><circle cx="18" cy="12" r="6.2" fill="#BC002D"/></svg>`,
	},
	{
		code:       "KR",
		regionName: "South Korea, KR",
		hostTokens: []string{"kr", "kor", "sel", "icn"},
		tokens:     []string{"kr", "kor", "sel", "icn"},
		phrases:    []string{"韩国", "韓國", "首尔", "首爾", "korea", "seoul", "asia-northeast3"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.16)"/><circle cx="18" cy="12" r="5.2" fill="#CD2E3A"/><path d="M12.8 12a5.2 5.2 0 0 0 10.4 0a2.6 2.6 0 0 1-5.2 0a2.6 2.6 0 0 0-5.2 0z" fill="#0047A0"/><g stroke="#111827" stroke-width="1.2" stroke-linecap="round"><line x1="6.5" y1="6.5" x2="10" y2="4"/><line x1="7.8" y1="8.2" x2="11.3" y2="5.7"/><line x1="26" y1="4" x2="29.5" y2="6.5"/><line x1="24.7" y1="5.7" x2="28.2" y2="8.2"/><line x1="6.5" y1="17.5" x2="10" y2="20"/><line x1="7.8" y1="15.8" x2="11.3" y2="18.3"/><line x1="26" y1="20" x2="29.5" y2="17.5"/><line x1="24.7" y1="18.3" x2="28.2" y2="15.8"/></g></svg>`,
	},
	{
		code:       "CN",
		regionName: "China, CN",
		hostTokens: []string{"cn", "hz", "bj", "sh", "sz", "gz"},
		tokens:     []string{"cn", "hz"},
		phrases:    []string{"杭州", "北京", "上海", "深圳", "广州", "廣州", "成都", "南京", "中国", "中國", "china", "hangzhou", "beijing", "shanghai", "shenzhen", "guangzhou"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#DE2910"/><polygon fill="#FFDE00" points="7,3.6 7.9,6.4 10.8,6.4 8.4,8.1 9.3,10.9 7,9.2 4.7,10.9 5.6,8.1 3.2,6.4 6.1,6.4"/><circle fill="#FFDE00" cx="12.6" cy="3.6" r="1"/><circle fill="#FFDE00" cx="14.4" cy="5.8" r="1"/><circle fill="#FFDE00" cx="14.4" cy="8.8" r="1"/><circle fill="#FFDE00" cx="12.6" cy="11" r="1"/></svg>`,
	},
	{
		code:       "US",
		regionName: "United States, US",
		hostTokens: []string{"us", "usa", "sc", "la", "lax", "sjc", "sea", "nyc", "iad", "dfw", "ord", "mia", "phx"},
		tokens:     []string{"us", "usa", "sc", "lax", "sjc", "sea", "nyc", "iad", "dfw", "ord"},
		phrases:    []string{"oregon", "iowa", "美国", "美國", "美西", "美东", "美中", "俄勒冈", "爱荷华", "南卡", "洛杉矶", "圣何塞", "硅谷", "西雅图", "纽约", "south carolina", "united states", "los angeles", "san jose", "seattle", "new york", "silicon valley", "virginia", "dallas", "chicago", "us-west", "us-east", "us-central"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><g fill="#B22234"><rect y="0" width="36" height="2.4"/><rect y="4.8" width="36" height="2.4"/><rect y="9.6" width="36" height="2.4"/><rect y="14.4" width="36" height="2.4"/><rect y="19.2" width="36" height="2.4"/></g><rect width="15" height="12" rx="1" fill="#3C3B6E"/></svg>`,
	},
	{
		code:       "GB",
		regionName: "United Kingdom, GB",
		hostTokens: []string{"gb", "uk", "lon", "lhr"},
		tokens:     []string{"gb", "uk", "lon", "lhr"},
		phrases:    []string{"英国", "英國", "伦敦", "倫敦", "london", "united kingdom", "britain", "europe-west2"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="gb-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#gb-c)"><rect width="36" height="24" fill="#012169"/><path d="M0 0l36 24M36 0L0 24" stroke="#FFFFFF" stroke-width="4.8"/><path d="M0 0l36 24M36 0L0 24" stroke="#C8102E" stroke-width="2.4"/><path d="M18 0v24M0 12h36" stroke="#FFFFFF" stroke-width="6.4"/><path d="M18 0v24M0 12h36" stroke="#C8102E" stroke-width="3.6"/></g></svg>`,
	},
	{
		code:       "DE",
		regionName: "Germany, DE",
		hostTokens: []string{"de", "deu", "fra"},
		tokens:     []string{"de", "deu", "fra"},
		phrases:    []string{"德国", "德國", "法兰克福", "法蘭克福", "柏林", "germany", "frankfurt", "berlin", "europe-west3"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="de-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#de-c)"><rect width="36" height="8" fill="#111827"/><rect y="8" width="36" height="8" fill="#DD0000"/><rect y="16" width="36" height="8" fill="#FFCE00"/></g></svg>`,
	},
	{
		code:       "FR",
		regionName: "France, FR",
		hostTokens: []string{"fr", "cdg", "par"},
		tokens:     []string{"fr", "cdg"},
		phrases:    []string{"法国", "法國", "巴黎", "france", "paris", "europe-west9"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="fr-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#fr-c)"><rect width="12" height="24" fill="#002395"/><rect x="12" width="12" height="24" fill="#FFFFFF"/><rect x="24" width="12" height="24" fill="#ED2939"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "NL",
		regionName: "Netherlands, NL",
		hostTokens: []string{"nl", "nld", "ams"},
		tokens:     []string{"nl", "nld", "ams"},
		phrases:    []string{"荷兰", "荷蘭", "阿姆斯特丹", "netherlands", "amsterdam", "europe-west4"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="nl-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#nl-c)"><rect width="36" height="8" fill="#AE1C28"/><rect y="8" width="36" height="8" fill="#FFFFFF"/><rect y="16" width="36" height="8" fill="#21468B"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "CA",
		regionName: "Canada, CA",
		hostTokens: []string{"ca", "can", "yyz", "yvr", "tor", "mtl"},
		tokens:     []string{"yyz", "yvr"},
		phrases:    []string{"加拿大", "多伦多", "温哥华", "蒙特利尔", "canada", "toronto", "vancouver", "montreal", "northamerica-northeast"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="ca-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#ca-c)"><rect width="36" height="24" fill="#FFFFFF"/><rect width="9" height="24" fill="#D80621"/><rect x="27" width="9" height="24" fill="#D80621"/><polygon fill="#D80621" points="18,5 19.3,9 22.8,8.2 20.8,11.2 23.2,12.8 19.5,13.8 20,16.5 18.6,15.8 18.6,19 17.4,19 17.4,15.8 16,16.5 16.5,13.8 12.8,12.8 15.2,11.2 13.2,8.2 16.7,9"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "AU",
		regionName: "Australia, AU",
		hostTokens: []string{"au", "aus", "syd", "mel"},
		tokens:     []string{"au", "aus", "syd", "mel"},
		phrases:    []string{"澳大利亚", "澳洲", "悉尼", "墨尔本", "australia", "sydney", "melbourne", "australia-southeast"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#012169"/><path d="M0 0l16 11M16 0L0 11" stroke="#FFFFFF" stroke-width="2.2"/><path d="M8 0v11M0 5.5h16" stroke="#FFFFFF" stroke-width="3.2"/><path d="M8 0v11M0 5.5h16" stroke="#C8102E" stroke-width="1.6"/><g fill="#FFFFFF"><circle cx="8" cy="17.5" r="2"/><circle cx="27" cy="6" r="1.1"/><circle cx="24" cy="11" r="1.1"/><circle cx="30" cy="11.5" r="1.1"/><circle cx="27" cy="17" r="1.3"/><circle cx="28.6" cy="14" r="0.7"/></g></svg>`,
	},
	{
		code:       "IN",
		regionName: "India, IN",
		hostTokens: []string{"in", "ind", "bom", "del", "maa"},
		tokens:     []string{"ind", "bom", "maa"},
		phrases:    []string{"印度", "孟买", "新德里", "india", "mumbai", "delhi", "asia-south"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="in-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#in-c)"><rect width="36" height="8" fill="#FF9933"/><rect y="8" width="36" height="8" fill="#FFFFFF"/><rect y="16" width="36" height="8" fill="#138808"/><circle cx="18" cy="12" r="2.7" fill="none" stroke="#000080" stroke-width="0.9"/><circle cx="18" cy="12" r="0.8" fill="#000080"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "MY",
		regionName: "Malaysia, MY",
		hostTokens: []string{"my", "mys", "kul"},
		tokens:     []string{"mys", "kul"},
		phrases:    []string{"马来西亚", "馬來西亞", "吉隆坡", "malaysia", "kuala lumpur"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#FFFFFF"/><g fill="#CC0001"><rect y="0" width="36" height="2.4"/><rect y="4.8" width="36" height="2.4"/><rect y="9.6" width="36" height="2.4"/><rect y="14.4" width="36" height="2.4"/><rect y="19.2" width="36" height="2.4"/></g><rect width="17" height="12" rx="1" fill="#010066"/><circle cx="7.4" cy="6" r="3.4" fill="#FFCC00"/><circle cx="8.6" cy="6" r="2.8" fill="#010066"/><circle cx="12.2" cy="6" r="1.4" fill="#FFCC00"/></svg>`,
	},
	{
		code:       "TH",
		regionName: "Thailand, TH",
		hostTokens: []string{"th", "tha", "bkk"},
		tokens:     []string{"th", "tha", "bkk"},
		phrases:    []string{"泰国", "泰國", "曼谷", "thailand", "bangkok"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="th-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#th-c)"><rect width="36" height="4" fill="#A51931"/><rect y="4" width="36" height="4" fill="#F4F5F8"/><rect y="8" width="36" height="8" fill="#2D2A4A"/><rect y="16" width="36" height="4" fill="#F4F5F8"/><rect y="20" width="36" height="4" fill="#A51931"/></g></svg>`,
	},
	{
		code:       "VN",
		regionName: "Vietnam, VN",
		hostTokens: []string{"vn", "vnm", "sgn", "han"},
		tokens:     []string{"vn", "vnm", "sgn"},
		phrases:    []string{"越南", "胡志明", "河内", "vietnam", "ho chi minh", "hanoi"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#DA251D"/><polygon fill="#FFFF00" points="18,5.8 19.6,10.6 24.6,10.6 20.5,13.5 22.1,18.2 18,15.3 13.9,18.2 15.5,13.5 11.4,10.6 16.4,10.6"/></svg>`,
	},
	{
		code:       "ID",
		regionName: "Indonesia, ID",
		hostTokens: []string{"id", "idn", "jkt", "cgk"},
		tokens:     []string{"idn", "jkt", "cgk"},
		phrases:    []string{"印度尼西亚", "印尼", "雅加达", "indonesia", "jakarta", "asia-southeast2"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="id-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#id-c)"><rect width="36" height="12" fill="#CE1126"/><rect y="12" width="36" height="12" fill="#FFFFFF"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/></svg>`,
	},
	{
		code:       "PH",
		regionName: "Philippines, PH",
		hostTokens: []string{"ph", "phl", "mnl"},
		tokens:     []string{"ph", "phl", "mnl"},
		phrases:    []string{"菲律宾", "菲律賓", "马尼拉", "philippines", "manila"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="ph-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#ph-c)"><rect width="36" height="12" fill="#0038A8"/><rect y="12" width="36" height="12" fill="#CE1126"/><polygon points="0,0 16,12 0,24" fill="#FFFFFF"/><circle cx="5.6" cy="12" r="2.6" fill="#FCD116"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "RU",
		regionName: "Russia, RU",
		hostTokens: []string{"ru", "rus", "mow", "svo"},
		tokens:     []string{"ru", "rus", "mow"},
		phrases:    []string{"俄罗斯", "俄羅斯", "莫斯科", "russia", "moscow"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="ru-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#ru-c)"><rect width="36" height="8" fill="#FFFFFF"/><rect y="8" width="36" height="8" fill="#0039A6"/><rect y="16" width="36" height="8" fill="#D52B1E"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/></svg>`,
	},
	{
		code:       "CH",
		regionName: "Switzerland, CH",
		hostTokens: []string{"ch", "che", "zrh"},
		tokens:     []string{"zrh"},
		phrases:    []string{"瑞士", "苏黎世", "蘇黎世", "switzerland", "zurich", "europe-west6"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#D52B1E"/><rect x="15.5" y="5" width="5" height="14" rx="0.5" fill="#FFFFFF"/><rect x="11" y="9.5" width="14" height="5" rx="0.5" fill="#FFFFFF"/></svg>`,
	},
	{
		code:       "SE",
		regionName: "Sweden, SE",
		hostTokens: []string{"se", "swe", "arn", "sto"},
		tokens:     []string{"swe", "arn"},
		phrases:    []string{"瑞典", "斯德哥尔摩", "sweden", "stockholm"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="se-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#se-c)"><rect width="36" height="24" fill="#006AA7"/><rect x="10" width="4.4" height="24" fill="#FECC00"/><rect y="9.8" width="36" height="4.4" fill="#FECC00"/></g></svg>`,
	},
	{
		code:       "FI",
		regionName: "Finland, FI",
		hostTokens: []string{"fi", "fin", "hel"},
		tokens:     []string{"fi", "fin", "hel"},
		phrases:    []string{"芬兰", "芬蘭", "赫尔辛基", "finland", "helsinki", "europe-north1"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="fi-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#fi-c)"><rect width="36" height="24" fill="#FFFFFF"/><rect x="10" width="5" height="24" fill="#003580"/><rect y="9.5" width="36" height="5" fill="#003580"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/></svg>`,
	},
	{
		code:       "IE",
		regionName: "Ireland, IE",
		hostTokens: []string{"ie", "irl", "dub"},
		tokens:     []string{"ie", "irl", "dub"},
		phrases:    []string{"爱尔兰", "愛爾蘭", "都柏林", "ireland", "dublin"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="ie-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#ie-c)"><rect width="12" height="24" fill="#169B62"/><rect x="12" width="12" height="24" fill="#FFFFFF"/><rect x="24" width="12" height="24" fill="#FF883E"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "PL",
		regionName: "Poland, PL",
		hostTokens: []string{"pl", "pol", "waw"},
		tokens:     []string{"pl", "pol", "waw"},
		phrases:    []string{"波兰", "波蘭", "华沙", "poland", "warsaw", "europe-central2"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="pl-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#pl-c)"><rect width="36" height="12" fill="#FFFFFF"/><rect y="12" width="36" height="12" fill="#DC143C"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.14)"/></svg>`,
	},
	{
		code:       "IT",
		regionName: "Italy, IT",
		hostTokens: []string{"it", "ita", "mil"},
		tokens:     []string{"ita", "mil"},
		phrases:    []string{"意大利", "米兰", "米蘭", "italy", "milan", "europe-west8"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="it-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#it-c)"><rect width="12" height="24" fill="#009246"/><rect x="12" width="12" height="24" fill="#FFFFFF"/><rect x="24" width="12" height="24" fill="#CE2B37"/></g><rect x="0.5" y="0.5" width="35" height="23" rx="2.5" fill="none" stroke="rgba(15,23,42,0.12)"/></svg>`,
	},
	{
		code:       "ES",
		regionName: "Spain, ES",
		hostTokens: []string{"es", "esp", "mad"},
		tokens:     []string{"esp", "mad"},
		phrases:    []string{"西班牙", "马德里", "馬德里", "spain", "madrid", "europe-southwest1"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="es-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#es-c)"><rect width="36" height="6" fill="#AA151B"/><rect y="6" width="36" height="12" fill="#F1BF00"/><rect y="18" width="36" height="6" fill="#AA151B"/></g></svg>`,
	},
	{
		code:       "BR",
		regionName: "Brazil, BR",
		hostTokens: []string{"br", "bra", "gru", "sao"},
		tokens:     []string{"br", "bra", "gru"},
		phrases:    []string{"巴西", "圣保罗", "聖保羅", "brazil", "sao paulo", "southamerica-east1"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#009C3B"/><polygon points="18,3.2 31.6,12 18,20.8 4.4,12" fill="#FFDF00"/><circle cx="18" cy="12" r="4.6" fill="#002776"/><path d="M13.6 11.4a8 8 0 0 1 8.8 1.4" fill="none" stroke="#FFFFFF" stroke-width="1"/></svg>`,
	},
	{
		code:       "AE",
		regionName: "United Arab Emirates, AE",
		hostTokens: []string{"ae", "uae", "dxb"},
		tokens:     []string{"ae", "uae", "dxb"},
		phrases:    []string{"阿联酋", "迪拜", "dubai", "united arab emirates"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><clipPath id="ae-c"><rect width="36" height="24" rx="3"/></clipPath><g clip-path="url(#ae-c)"><rect width="36" height="8" fill="#00732F"/><rect y="8" width="36" height="8" fill="#FFFFFF"/><rect y="16" width="36" height="8" fill="#111827"/><rect width="9" height="24" fill="#FF0000"/></g></svg>`,
	},
	{
		code:       "TR",
		regionName: "Turkey, TR",
		hostTokens: []string{"tr", "tur", "ist"},
		tokens:     []string{"tr", "tur", "ist"},
		phrases:    []string{"土耳其", "伊斯坦布尔", "turkey", "istanbul"},
		svg:        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#E30A17"/><circle cx="14.5" cy="12" r="5" fill="#FFFFFF"/><circle cx="16.2" cy="12" r="4" fill="#E30A17"/><polygon fill="#FFFFFF" points="21.5,9.5 22.3,11.3 24.3,11.3 22.7,12.4 23.3,14.2 21.5,13.1 19.7,14.2 20.3,12.4 18.7,11.3 20.7,11.3"/></svg>`,
	},
}

var (
	siteRegionByCode map[string]siteRegionSpec
	autoFlagMu       sync.RWMutex
	autoFlagCode     string
	autoFlagRegion   string
)

func init() {
	siteRegionByCode = make(map[string]siteRegionSpec, len(siteRegions))
	for _, r := range siteRegions {
		siteRegionByCode[r.code] = r
	}
}

// extractEmojiFlagCode 解析文本中首个 Unicode 国旗/区旗 Emoji（两个连续 Regional Indicator 字符）为 ISO 两位码。
func extractEmojiFlagCode(text string) string {
	var prev rune
	for _, r := range text {
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			if prev >= 0x1F1E6 && prev <= 0x1F1FF {
				code := string([]byte{byte('A' + (prev - 0x1F1E6)), byte('A' + (r - 0x1F1E6))})
				if code != "UN" {
					return code
				}
			}
			prev = r
		} else {
			prev = 0
		}
	}
	return ""
}

// matchPrefixToken 检查子域首段或品牌首词（如 "tw.example.com"、"tw-direct"、"TW-Dev-VPS"、"hk6-direct"）。
// 域名首标签允许全部 hostTokens；品牌名首词仅在全大写（如 "MY-VPS"）或属于无歧义 tokens 时匹配，避免 "My-Server" 误判为马来西亚。
func matchPrefixToken(raw string, isDomain bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	origHead := trimmed
	if isDomain {
		if idx := strings.IndexByte(origHead, '.'); idx > 0 {
			origHead = origHead[:idx]
		}
	}
	if idx := strings.IndexAny(origHead, "-_ /|·"); idx > 0 {
		origHead = origHead[:idx]
	}
	s := strings.ToLower(origHead)
	base := strings.TrimRight(s, "0123456789")
	if base == "" {
		return ""
	}
	allUpper := origHead == strings.ToUpper(origHead) && origHead != strings.ToLower(origHead)
	for _, r := range siteRegions {
		if isDomain || allUpper {
			for _, tok := range r.hostTokens {
				if s == tok || base == tok {
					return r.code
				}
			}
		} else {
			for _, tok := range r.tokens {
				if s == tok || base == tok {
					return r.code
				}
			}
		}
	}
	return ""
}

func matchRegionText(text string, allowHostTokens bool) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return ""
	}
	for _, r := range siteRegions {
		for _, p := range r.phrases {
			if strings.Contains(lower, p) {
				return r.code
			}
		}
	}
	for _, r := range siteRegions {
		for _, tok := range r.tokens {
			if hasRegionToken(lower, tok) {
				return r.code
			}
		}
		if allowHostTokens {
			for _, tok := range r.hostTokens {
				if hasRegionToken(lower, tok) {
					return r.code
				}
			}
		}
	}
	return ""
}

// resolveStaticSiteFlagCode 仅基于本地配置（Emoji 国旗、RegionName、域名/品牌前缀、地区关键词）推断站点国家/地区代码。
func resolveStaticSiteFlagCode() string {
	candidates := []string{cfg.RegionName, cfg.ProfileTitle, cfg.BrandName, cfg.SubscribeHost, cfg.NodeDomain}
	if len(cfg.Nodes) > 0 {
		candidates = append(candidates, cfg.Nodes[0].Name)
	}
	for _, c := range candidates {
		if code := extractEmojiFlagCode(c); code != "" {
			return code
		}
	}
	if code := matchRegionText(cfg.RegionName, true); code != "" {
		return code
	}
	for _, c := range []string{cfg.SubscribeHost, cfg.NodeDomain} {
		if code := matchPrefixToken(c, true); code != "" {
			return code
		}
	}
	if code := matchPrefixToken(cfg.BrandName, false); code != "" {
		return code
	}
	if code := matchRegionText(strings.Join(candidates, " "), false); code != "" {
		return code
	}
	return defaultSiteFlagCode
}

func resolveSiteFlagCode() string {
	if code := resolveStaticSiteFlagCode(); code != defaultSiteFlagCode {
		return code
	}
	autoFlagMu.RLock()
	cached := autoFlagCode
	autoFlagMu.RUnlock()
	if cached != "" {
		return cached
	}
	return defaultSiteFlagCode
}

// refreshAutoRegionFlag 仅当静态配置无法识别地区时，异步按公网出口 IP 自动识别一次国家/地区码并缓存。
func refreshAutoRegionFlag() {
	if resolveStaticSiteFlagCode() != defaultSiteFlagCode {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipwho.is/?fields=success,country_code,country", nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var payload struct {
		Success     bool   `json:"success"`
		CountryCode string `json:"country_code"`
		Country     string `json:"country"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil || !payload.Success {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(payload.CountryCode))
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
		return
	}
	autoFlagMu.Lock()
	autoFlagCode = code
	if strings.TrimSpace(payload.Country) != "" {
		autoFlagRegion = strings.TrimSpace(payload.Country) + ", " + code
	}
	autoFlagMu.Unlock()
}

// hasRegionToken 要求 tok 前后是文本边界或非 ASCII 字母数字，避免 "plus" 命中 "us"。
func hasRegionToken(text, tok string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], tok)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(tok)
		if (start == 0 || !isASCIIAlnum(text[start-1])) && (end == len(text) || !isASCIIAlnum(text[end])) {
			return true
		}
		i = start + 1
	}
}

func isASCIIAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func siteFlagSVG(code string) string {
	norm := strings.ToUpper(strings.TrimSpace(code))
	if r, ok := siteRegionByCode[norm]; ok {
		return r.svg
	}
	if len(norm) == 2 && norm != defaultSiteFlagCode && norm[0] >= 'A' && norm[0] <= 'Z' && norm[1] >= 'A' && norm[1] <= 'Z' {
		return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#1E3A8A"/><text x="18" y="16" text-anchor="middle" fill="#FFFFFF" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,sans-serif" font-size="11.5" font-weight="700" letter-spacing="0.5">%s</text></svg>`, norm)
	}
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 24"><rect width="36" height="24" rx="3" fill="#2563EB"/><circle cx="18" cy="12" r="7" fill="none" stroke="#FFFFFF" stroke-width="1.6"/><ellipse cx="18" cy="12" rx="3.5" ry="7" fill="none" stroke="#FFFFFF" stroke-width="1.3"/><line x1="11" y1="12" x2="25" y2="12" stroke="#FFFFFF" stroke-width="1.3"/></svg>`
}

func brandFlagHTML() string {
	code := resolveSiteFlagCode()
	svg := siteFlagSVG(code)
	svg = strings.Replace(svg, `<svg `, `<svg style="width:22px;height:15px;border-radius:3px;vertical-align:-2px;margin-right:7px;flex-shrink:0;box-shadow:0 1px 2px rgba(0,0,0,0.12);" `, 1)
	return svg
}

func defaultRegionName() string {
	if s := strings.TrimSpace(cfg.RegionName); s != "" {
		return s
	}
	code := resolveSiteFlagCode()
	if r, ok := siteRegionByCode[code]; ok {
		return r.regionName
	}
	autoFlagMu.RLock()
	region := autoFlagRegion
	autoFlagMu.RUnlock()
	if region != "" {
		return region
	}
	if code != "" && code != defaultSiteFlagCode {
		return code
	}
	return "Global"
}

func faviconHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write([]byte(siteFlagSVG(resolveSiteFlagCode())))
}
