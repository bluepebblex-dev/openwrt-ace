#!/usr/bin/env python3
# 生成 LuCI 地球详情页 view（files/.../view/ace/atlas_detail.htm）。
# 从 overview.htm 抽取 const LAND=[...]（110m 陆地轮廓，超长单行，手工抄必错），
# 内联进详情页，保证两页大陆形状完全一致。CC 表（249 国 cc→中心点+中文名）
# 作为本脚本内的唯一数据源，改国家名/落点只改这里再重跑。
#
# 用法：python3 tools/make_atlas_detail.py
# 产出：files/usr/lib/lua/luci/view/ace/atlas_detail.htm
import re, os, io, sys, json

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OVR = os.path.join(ROOT, "files/usr/lib/lua/luci/view/ace/overview.htm")
OUT = os.path.join(ROOT, "files/usr/lib/lua/luci/view/ace/atlas_detail.htm")

# 249 国（250 ISO-3166 alpha-2 国家码 − aq 南极）：cc -> (经度, 纬度, 中文名)
# 中心点取首都/重心近似，足够把发光点亮在正确大洲位置。
CC = {
"AD":(1.55,42.5,"安道尔"),"AE":(54.4,24.2,"阿联酋"),"AF":(66.1,33.9,"阿富汗"),
"AG":(-61.8,17.1,"安提瓜和巴布达"),"AI":(-63.1,18.2,"安圭拉"),"AL":(20.0,41.2,"阿尔巴尼亚"),
"AX":(21.0,60.5,"奥兰群岛"),"AM":(44.5,40.5,"亚美尼亚"),"AO":(13.2,-8.8,"安哥拉"),"AQ":(10.0,-75.0,"南极洲"),
"AR":(-64.6,-34.6,"阿根廷"),"AS":(-142.0,-14.3,"美属萨摩亚"),"AT":(14.5,48.2,"奥地利"),
"AU":(133.8,-25.3,"澳大利亚"),"AW":(-70.0,17.3,"阿鲁巴"),"AZ":(47.6,40.3,"阿塞拜疆"),
"BA":(17.9,43.9,"波斯尼亚和黑塞哥维那"),"BB":(-59.5,13.2,"巴巴多斯"),"BD":(90.4,23.8,"孟加拉国"),
"BE":(4.5,50.5,"比利时"),"BF":(-1.5,12.4,"布基纳法索"),"BG":(25.5,42.8,"保加利亚"),
"BH":(50.6,26.0,"巴林"),"BI":(30.8,-3.4,"布隆迪"),"BJ":(2.3,9.3,"贝宁"),
"BL":(-62.8,17.9,"圣巴泰勒米"),"BM":(-64.8,32.3,"百慕大"),"BN":(114.9,4.5,"文莱"),
"BO":(-63.6,-16.6,"玻利维亚"),"BQ":(-68.2,18.0,"加勒比荷兰"),"BR":(-52.9,-14.2,"巴西"),
"BS":(-77.4,25.0,"巴哈马"),"BT":(90.4,27.5,"不丹"),"BV":(3.4,-54.4,"布韦岛"),
"BW":(24.7,-22.4,"博茨瓦纳"),"BY":(27.9,53.7,"白俄罗斯"),"BZ":(-88.8,17.2,"伯利兹"),
"CA":(-97.4,56.1,"加拿大"),"CC":(97.0,-12.2,"科科斯群岛"),"CD":(23.4,-2.9,"刚果（金）"),
"CF":(23.5,6.6,"中非共和国"),"CG":(15.3,0.3,"刚果（布）"),"CH":(8.2,46.8,"瑞士"),
"CI":(-5.3,7.5,"科特迪瓦"),"CK":(-159.8,-21.2,"库克群岛"),"CL":(-70.7,-38.7,"智利"),
"CM":(12.7,7.4,"喀麦隆"),"CN":(104.2,35.9,"中国"),"CO":(-71.6,4.6,"哥伦比亚"),
"CR":(-84.0,9.7,"哥斯达黎加"),"CU":(-79.5,21.5,"古巴"),"CV":(-23.5,16.0,"佛得角"),
"CW":(-69.1,12.2,"库拉索"),"CX":(96.9,-10.5,"圣诞岛"),"CY":(33.4,35.1,"塞浦路斯"),
"CZ":(15.3,49.8,"捷克"),"DE":(9.9,51.1,"德国"),"DJ":(42.6,11.8,"吉布提"),
"DK":(9.5,56.3,"丹麦"),"DM":(-61.4,15.4,"多米尼克"),"DO":(-70.2,19.0,"多米尼加"),
"DZ":(2.5,28.0,"阿尔及利亚"),"EC":(-77.6,-1.8,"厄瓜多尔"),"EE":(25.0,58.6,"爱沙尼亚"),
"EG":(30.1,26.8,"埃及"),"EH":(-13.2,24.2,"西撒哈拉"),"ER":(38.8,15.2,"厄立特里亚"),
"ES":(-4.0,40.0,"西班牙"),"ET":(39.3,9.1,"埃塞俄比亚"),"FI":(26.0,64.0,"芬兰"),
"FJ":(179.0,-18.0,"斐济"),"FK":(-59.2,-51.8,"福克兰群岛"),"FM":(150.0,7.4,"密克罗尼西亚"),
"FO":(-7.0,62.0,"法罗群岛"),"FR":(2.2,46.6,"法国"),"GA":(11.5,-0.8,"加蓬"),
"GB":(-3.4,55.4,"英国"),"GD":(-61.2,12.2,"格林纳达"),"GE":(43.5,42.3,"格鲁吉亚"),
"GF":(-53.1,4.0,"法属圭亚那"),"GG":(-2.6,49.5,"根西岛"),"GH":(-1.0,8.0,"加纳"),
"GI":(-5.4,36.1,"直布罗陀"),"GL":(-41.7,71.7,"格陵兰"),"GM":(-16.6,13.4,"冈比亚"),
"GN":(-11.8,10.8,"几内亚"),"GP":(-61.5,16.2,"瓜德罗普"),"GQ":(10.3,1.7,"赤道几内亚"),
"GR":(21.8,39.1,"希腊"),"GS":(-59.1,-54.0,"南乔治亚"),"GT":(-90.2,15.8,"危地马拉"),
"GU":(144.6,13.4,"关岛"),"GW":(-14.4,12.0,"几内亚比绍"),"GY":(-58.9,5.0,"圭亚那"),
"HK":(114.2,22.3,"中国香港（中国）"),"HM":(73.5,-53.1,"赫德岛"),"HN":(-86.6,15.2,"洪都拉斯"),
"HR":(15.9,45.8,"克罗地亚"),"HT":(-72.3,19.0,"海地"),"HU":(19.5,47.2,"匈牙利"),
"ID":(108.6,-2.5,"印度尼西亚"),"IE":(-8.2,53.4,"爱尔兰"),"IL":(34.9,31.0,"以色列"),
"IM":(-4.5,54.3,"马恩岛"),"IN":(79.0,22.4,"印度"),"IO":(72.5,6.8,"英属印度洋领地"),
"IQ":(44.4,34.3,"伊拉克"),"IR":(55.3,34.3,"伊朗"),"IS":(-19.0,65.0,"冰岛"),
"IT":(12.5,42.8,"意大利"),"JE":(-2.1,49.2,"泽西岛"),"JM":(-77.3,18.1,"牙买加"),
"JO":(37.0,30.6,"约旦"),"JP":(138.3,36.2,"日本"),"KE":(37.9,1.0,"肯尼亚"),
"KG":(74.6,41.2,"吉尔吉斯斯坦"),"KH":(104.9,11.6,"柬埔寨"),"KI":(173.0,-0.8,"基里巴斯"),
"KM":(43.3,-11.7,"科摩罗"),"KN":(-62.7,17.3,"圣基茨和尼维斯"),"KP":(127.5,40.0,"朝鲜"),
"KR":(127.5,36.2,"韩国"),"KW":(47.8,29.3,"科威特"),"KY":(-81.4,19.3,"开曼群岛"),
"KZ":(66.9,48.0,"哈萨克斯坦"),"LA":(102.5,19.9,"老挝"),"LB":(35.9,34.0,"黎巴嫩"),
"LC":(-61.0,13.9,"圣卢西亚"),"LI":(9.5,47.2,"列支敦士登"),"LK":(80.7,7.9,"斯里兰卡"),
"LR":(-9.4,6.4,"利比里亚"),"LS":(28.2,-29.6,"莱索托"),"LT":(23.9,55.3,"立陶宛"),
"LU":(6.1,49.6,"卢森堡"),"LV":(25.0,56.9,"拉脱维亚"),"LY":(17.1,26.3,"利比亚"),
"MA":(-7.1,32.0,"摩洛哥"),"MC":(7.4,43.7,"摩纳哥"),"MD":(28.5,47.4,"摩尔多瓦"),
"ME":(19.2,42.7,"黑山"),"MF":(-63.0,16.2,"圣马丁"),"MG":(46.9,-19.4,"马达加斯加"),
"MH":(165.6,7.1,"马绍尔群岛"),"MK":(21.7,41.6,"北马其顿"),"ML":(-3.9,17.6,"马里"),
"MM":(95.9,21.9,"缅甸"),"MN":(103.8,46.9,"蒙古"),"MO":(113.5,22.2,"中国澳门（中国）"),
"MP":(145.0,15.2,"北马里亚纳群岛"),"MQ":(-61.0,14.7,"马提尼克"),"MR":(-10.0,20.0,"毛里塔尼亚"),
"MS":(-62.2,16.7,"蒙特塞拉特"),"MT":(14.4,35.9,"马耳他"),"MU":(57.6,-20.2,"毛里求斯"),
"MV":(73.2,3.2,"马尔代夫"),"MW":(34.3,-13.3,"马拉维"),"MX":(-102.4,23.6,"墨西哥"),
"MY":(101.9,3.9,"马来西亚"),"MZ":(35.5,-18.7,"莫桑比克"),"NA":(17.2,-22.9,"纳米比亚"),
"NC":(165.5,-21.0,"新喀里多尼亚"),"NE":(8.1,17.6,"尼日尔"),"NF":(168.1,-29.0,"诺福克岛"),
"NG":(8.0,9.1,"尼日利亚"),"NI":(-85.2,12.9,"尼加拉瓜"),"NL":(5.3,52.1,"荷兰"),
"NO":(9.0,61.0,"挪威"),"NP":(84.1,28.4,"尼泊尔"),"NR":(166.9,-0.5,"瑙鲁"),
"NU":(-169.9,-19.0,"纽埃"),"NZ":(174.8,-40.9,"新西兰"),"OM":(56.0,20.4,"阿曼"),
"PA":(-80.0,9.0,"巴拿马"),"PE":(-74.4,-11.3,"秘鲁"),"PF":(-149.5,-17.7,"法属波利尼西亚"),
"PG":(145.5,-6.3,"巴布亚新几内亚"),"PH":(122.5,12.9,"菲律宾"),"PK":(69.3,29.9,"巴基斯坦"),
"PL":(19.4,52.1,"波兰"),"PM":(-56.5,46.8,"圣皮埃尔和密克隆"),"PN":(-86.3,-24.5,"皮特凯恩群岛"),
"PR":(-66.1,18.2,"波多黎各"),"PS":(35.2,31.9,"巴勒斯坦"),"PT":(-8.2,39.7,"葡萄牙"),
"PW":(138.1,7.5,"帕劳"),"PY":(-58.4,-23.4,"巴拉圭"),"QA":(51.2,25.2,"卡塔尔"),
"RE":(55.5,-21.1,"留尼汪"),"RO":(25.0,45.9,"罗马尼亚"),"RS":(20.2,44.0,"塞尔维亚"),
"RU":(90.1,55.7,"俄罗斯"),"RW":(30.4,-2.0,"卢旺达"),"SA":(44.1,24.0,"沙特阿拉伯"),
"SB":(159.7,-8.5,"所罗门群岛"),"SC":(55.5,-4.7,"塞舌尔"),"SD":(30.2,17.7,"苏丹"),
"SE":(16.0,62.0,"瑞典"),"SG":(103.8,1.4,"新加坡"),"SH":(-5.7,-15.9,"圣赫勒拿"),
"SI":(14.8,46.2,"斯洛文尼亚"),"SJ":(17.2,78.2,"斯瓦尔巴"),"SK":(19.7,48.7,"斯洛伐克"),
"SL":(-11.8,8.5,"塞拉利昂"),"SM":(12.5,43.9,"圣马力诺"),"SN":(-14.4,14.5,"塞内加尔"),
"SO":(46.2,5.2,"索马里"),"SR":(-56.0,4.0,"苏里南"),"SS":(29.9,7.5,"南苏丹"),
"ST":(7.5,0.2,"圣多美和普林西比"),"SV":(-88.9,13.8,"萨尔瓦多"),"SX":(-63.1,18.0,"圣马丁"),
"SY":(38.5,35.0,"叙利亚"),"SZ":(31.3,-26.5,"斯威士兰"),"TC":(-71.1,21.7,"特克斯和凯科斯"),
"TD":(18.6,15.5,"乍得"),
"TG":(0.8,8.6,"多哥"),"TH":(101.0,15.1,"泰国"),"TJ":(71.0,38.9,"塔吉克斯坦"),
"TK":(-171.2,-9.2,"托克劳"),"TL":(125.9,-8.9,"东帝汶"),"TM":(59.5,39.0,"土库曼斯坦"),
"TN":(10.2,34.0,"突尼斯"),"TO":(-175.2,-21.2,"汤加"),"TR":(35.2,39.0,"土耳其"),
"TT":(-61.2,10.5,"特立尼达和多巴哥"),"TV":(-179.2,-9.5,"图瓦卢"),"TF":(69.0,-49.0,"法属南部领地"),"TW":(121.0,23.7,"中国台湾（中国）"),
"TZ":(34.9,-5.2,"坦桑尼亚"),"UA":(31.2,48.4,"乌克兰"),"UG":(32.3,1.4,"乌干达"),
"UM":(-162.0,11.1,"美属北马里亚纳"),"US":(-98.6,39.8,"美国"),"UY":(-56.0,-32.8,"乌拉圭"),
"UZ":(64.6,41.4,"乌兹别克斯坦"),"VA":(12.5,41.9,"梵蒂冈"),"VC":(-61.2,13.1,"圣文森特和格林纳丁斯"),
"VE":(-66.6,6.4,"委内瑞拉"),"VG":(-64.4,18.4,"英属维尔京群岛"),"VI":(-64.9,18.3,"美属维尔京群岛"),
"VN":(105.8,14.1,"越南"),"VU":(166.9,-15.7,"瓦努阿图"),"WF":(-176.2,-13.3,"瓦利斯和富图纳"),
"WS":(-172.9,-13.8,"萨摩亚"),"XK":(20.9,42.7,"科索沃"),"YE":(45.0,17.0,"也门"),
"YT":(45.2,-12.8,"马约特"),"ZA":(24.7,-30.6,"南非"),"ZM":(27.9,-14.0,"赞比亚"),
"ZW":(29.2,-19.0,"津巴布韦"),
}

# 分母 249 = 上面这 250 个码（含 aq）去掉 aq。这里按「可点亮」口径列出：
# 详情页把 aq 当普通码处理（永远点不亮，单独走极地打卡），所以可点亮全集 = 除 aq 外。
ALL_CC = sorted(k for k in CC if k != "AQ")
DENOM = len(ALL_CC)
print("可点亮国家码:", DENOM, "(分母)")

# 抽 overview 的 LAND
ov = io.open(OVR, encoding="utf-8").read()
m = re.search(r"const LAND=(\[\[.*?\]\]);", ov, re.S)
if not m:
    sys.exit("LAND not found in overview.htm")
LAND = m.group(1)
print("LAND 顶点:", LAND.count("],["), "+ rings")

TPL = io.open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "atlas_detail.template.htm"),
              encoding="utf-8").read()

# 把 LAND、真实国界版图、极地轮廓和分母注入模板
SHAPES = io.open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "cc_shapes.js.txt"),
                 encoding="utf-8").read()
NP = io.open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "np_shapes.js.txt"),
             encoding="utf-8").read()
FLAGS = io.open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "flags_data.js.txt"),
                encoding="utf-8").read()
html = (TPL.replace("%%LAND%%", LAND).replace("%%DENOM%%", str(DENOM))
            .replace("%%SHAPES%%", SHAPES).replace("%%NP%%", NP)
            .replace("%%FLAGS%%", FLAGS))

# 生成 CC 表 JS：只保留可点亮的（除 aq），aq 给个南极坐标但不进分母
cc_js_lines = []
for c in ALL_CC:
    lon, lat, name = CC[c]
    cc_js_lines.append('"%s":[%s,%s,"%s"]' % (c, repr(lon), repr(lat), name))
cc_js = "{\n\t" + ",\n\t".join(cc_js_lines) + "\n}"
html = html.replace("%%CCTABLE%%", cc_js)

# 地球攻略清单：files/usr/share/ace/atlas/quests.tsv（cc / group / hook / url），
# 中文名从 CC 表补齐；同一份文件也是控制器 api_atlas_quest 的白名单。
QUEST_FILE = os.path.join(ROOT, "files/usr/share/ace/atlas/quests.tsv")
quests, seen_q = [], set()
with io.open(QUEST_FILE, encoding="utf-8") as fq:
    for line in fq:
        line = line.rstrip("\n")
        if not line or line.startswith("#"):
            continue
        parts = line.split("\t")
        if len(parts) < 4:
            sys.exit("quests.tsv: bad line: %r" % line)
        cc, grp, hook, url = parts[0], parts[1], parts[2], parts[3]
        if cc not in CC or cc == "AQ":
            sys.exit("quests.tsv: %s not in CC table" % cc)
        if cc in seen_q:
            sys.exit("quests.tsv: duplicate %s" % cc)
        seen_q.add(cc)
        quests.append({"cc": cc, "group": grp, "name": CC[cc][2], "hook": hook, "url": url})
print("地球攻略:", len(quests), "国 /", len({q["group"] for q in quests}), "组")
html = html.replace("%%QUESTS%%", json.dumps(quests, ensure_ascii=False))
if "%%QUESTS%%" in html:
    sys.exit("%%QUESTS%% placeholder missing in template")

# 足迹回顾：files/usr/share/ace/atlas/footprints.tsv
# （cc / 吃 / 喝 / 玩 / 历史 / 文化 / 艺术 / 景点 / 冷知识，249 行，只随本页注入，不开放写接口）
FP_FILE = os.path.join(ROOT, "files/usr/share/ace/atlas/footprints.tsv")
footprints, seen_fp = {}, set()
with io.open(FP_FILE, encoding="utf-8") as ff:
    for line in ff:
        line = line.rstrip("\n")
        if not line or line.startswith("#"):
            continue
        parts = line.split("\t")
        if len(parts) != 9:
            sys.exit("footprints.tsv: bad line (%d cols): %r" % (len(parts), line[:60]))
        cc = parts[0]
        if cc not in CC or cc == "AQ":
            sys.exit("footprints.tsv: %s not in CC table" % cc)
        if cc in seen_fp:
            sys.exit("footprints.tsv: duplicate %s" % cc)
        if any(not x.strip() for x in parts[1:]):
            sys.exit("footprints.tsv: empty field in %s" % cc)
        seen_fp.add(cc)
        footprints[cc] = parts[1:]
missing_fp = [c for c in ALL_CC if c not in footprints]
if missing_fp:
    sys.exit("footprints.tsv: missing %d countries: %s" % (len(missing_fp), ",".join(missing_fp[:10])))
print("足迹回顾:", len(footprints), "国")
fp_json = json.dumps(footprints, ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/")
html = html.replace("%%FOOTPRINTS%%", fp_json)
if "%%FOOTPRINTS%%" in html:
    sys.exit("%%FOOTPRINTS%% placeholder missing in template")

# 足迹回顾的点击链接：离线预生成 files/usr/share/ace/atlas/footprints_urls.json
# （cc -> [8 条中文维基 URL] 与 cc -> 国家条目 URL），无运行时外部请求
URL_FILE = os.path.join(ROOT, "files/usr/share/ace/atlas/footprints_urls.json")
with io.open(URL_FILE, encoding="utf-8") as uf:
    fp_urls = json.load(uf)
if set(fp_urls.get("items", {})) != set(ALL_CC):
    sys.exit("footprints_urls.json: country set mismatch")
for cc, arr in fp_urls["items"].items():
    if len(arr) != 8 or any(not isinstance(u, str) or not u.startswith("https://zh.wikipedia.org/") for u in arr):
        sys.exit("footprints_urls.json: bad URLs for %s" % cc)
urls_json = json.dumps(fp_urls["items"], ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/")
ccu_json = json.dumps(fp_urls["cc"], ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/")
html = html.replace("%%FP_URLS%%", urls_json).replace("%%FP_CC_URL%%", ccu_json)
if "%%FP_URLS%%" in html or "%%FP_CC_URL%%" in html:
    sys.exit("FP_URLS/FP_CC_URL placeholder missing in template")

io.open(OUT, "w", encoding="utf-8").write(html)
print("written:", OUT, len(html), "bytes")
