package main

import "strings"

// These labels only localize provider text. They do not infer a place from an ASN.
var geoCountryZH = map[string]string{
	"china": "中国", "hong kong": "中国香港", "macao": "中国澳门", "macau": "中国澳门", "taiwan": "台湾",
	"japan": "日本", "singapore": "新加坡", "united states": "美国", "united kingdom": "英国",
	"south korea": "韩国", "republic of korea": "韩国", "germany": "德国", "france": "法国",
	"australia": "澳大利亚", "canada": "加拿大", "netherlands": "荷兰", "russia": "俄罗斯",
	"india": "印度", "malaysia": "马来西亚", "thailand": "泰国", "vietnam": "越南", "indonesia": "印度尼西亚",
}

var geoRegionZH = map[string]string{
	"anhui sheng": "安徽省", "beijing": "北京市", "chongqing shi": "重庆市", "chongqing": "重庆市",
	"fujian sheng": "福建省", "gansu sheng": "甘肃省", "guangdong sheng": "广东省", "guizhou sheng": "贵州省",
	"hainan sheng": "海南省", "hebei sheng": "河北省", "heilongjiang sheng": "黑龙江省", "henan sheng": "河南省",
	"hubei sheng": "湖北省", "hunan sheng": "湖南省", "jiangsu sheng": "江苏省", "jiangxi sheng": "江西省",
	"jilin sheng": "吉林省", "liaoning sheng": "辽宁省", "qinghai sheng": "青海省", "shaanxi sheng": "陕西省",
	"shandong sheng": "山东省", "shanghai": "上海市", "shanghai shi": "上海市", "shanxi sheng": "山西省",
	"sichuan sheng": "四川省", "tianjin shi": "天津市", "tianjin": "天津市", "yunnan sheng": "云南省", "zhejiang sheng": "浙江省",
	"guangxi zhuangzu zizhiqu": "广西壮族自治区", "nei mongol zizhiqu": "内蒙古自治区",
	"ningxia huizu zizhiqu": "宁夏回族自治区", "xinjiang uygur zizhiqu": "新疆维吾尔自治区", "xizang zizhiqu": "西藏自治区",
	"hong kong": "中国香港", "macao": "中国澳门", "macau": "中国澳门", "central singapore": "新加坡中区", "tokyo": "东京都",
}

var geoCityZH = map[string]string{
	"beijing": "北京", "danzhou": "儋州", "fuzhou": "福州", "hangzhou": "杭州", "hefei": "合肥",
	"hong kong": "中国香港", "huzhou": "湖州", "nanchang": "南昌", "nanjing": "南京", "shangrao": "上饶",
	"shaoxing": "绍兴", "singapore": "新加坡", "tianjin": "天津", "tokyo": "东京", "xining": "西宁", "yuzhong": "渝中区",
}

var geoNetworkZH = map[string]string{
	"china mobile communications corporation": "中国移动",
	"china telecom":                                              "中国电信",
	"china unicom":                                               "中国联通",
	"china unicom china169 backbone":                             "中国联通 China169 骨干网",
	"asn for tianjin provincial net of ct":                       "中国电信天津网络",
	"amazon.com, inc.":                                           "亚马逊",
	"amazon data services japan":                                 "亚马逊日本数据服务",
	"chinanet chongqing province network":                        "中国电信重庆网络",
	"chinanet fujian province network":                           "中国电信福建网络",
	"chinanet jiangxi province network":                          "中国电信江西网络",
	"chinanet tianjin province network":                          "中国电信天津网络",
	"chinanet zhejiang province network":                         "中国电信浙江网络",
	"chinanet anhui province network":                            "中国电信安徽网络",
	"chinanet-zj zhongxin node network":                          "中国电信浙江 Zhongxin 节点网络",
	"china unicom jiangsu province network":                      "中国联通江苏网络",
	"china unicom zhejiang province network":                     "中国联通浙江网络",
	"unicom zhejiang province network":                           "中国联通浙江网络",
	"chinatelecom ipv6 address for mobile":                       "中国电信移动业务 IPv6",
	"gsl networks pty ltd":                                       "GSL Networks 公司",
	"gsl networks pty ltd - singapore":                           "GSL Networks 公司（新加坡）",
	"ikuuu network ltd":                                          "IKUUU 网络公司",
	"kidc limited":                                               "KIDC 有限公司",
	"private customer":                                           "私人客户",
	"no.31,jin-rong street":                                      "地址记录：金融街31号",
	"xining city,xining telecom jianguolu node,qinghai province": "中国电信青海西宁建国路节点",
}

func geoLabelZH(value string, labels map[string]string) string {
	if translated, ok := labels[strings.ToLower(strings.Join(strings.Fields(value), " "))]; ok {
		return translated
	}
	return value
}

func geoPlaceZH(geo sourceGeo) string {
	parts := []string{}
	original := []string{geo.Country, geo.Region, geo.City}
	for i, value := range []string{geoLabelZH(geo.Country, geoCountryZH), geoLabelZH(geo.Region, geoRegionZH), geoLabelZH(geo.City, geoCityZH)} {
		if i > 0 && strings.EqualFold(strings.TrimSpace(original[i]), strings.TrimSpace(original[i-1])) {
			continue
		}
		if value != "" && (len(parts) == 0 || parts[len(parts)-1] != value) {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " · ")
}

func geoOriginalPlace(geo sourceGeo) string {
	parts := []string{}
	for _, value := range []string{geo.Country, geo.Region, geo.City} {
		if value != "" && (len(parts) == 0 || parts[len(parts)-1] != value) {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " · ")
}
