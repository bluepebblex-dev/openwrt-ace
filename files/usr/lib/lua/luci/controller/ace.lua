-- ACE 的 LuCI 入口。
--
-- 只做三件事：渲染页面、把 /etc/ace/state.json 变成 JSON、转发 start/stop。
-- 真正的连接逻辑在引擎里，这里不复制任何一份。
--
-- 安全模型：所有写接口（action/save/clearlog）只接受 POST，并校验 LuCI
-- 会话 token（context.authtoken）。没有这层，任何网页里一个 <img> 标签
-- 就能借已登录管理员的会话重启服务或改配置（CSRF）。读接口保持 GET。

module("luci.controller.ace", package.seeall)

local fs = require "nixio.fs"
local sys = require "luci.sys"
local http = require "luci.http"

-- 单份日志超过这个字节数就在被读取时截断（保 inode，见 api_action）。
-- run.sh 只在启动时截断一次，长跑期间引擎若循环报错会把 tmpfs 写满。
local LOG_MAX = 1024 * 1024

function index()
	if not fs.access("/etc/config/ace") then
		return
	end

	local page = entry({"admin", "services", "ace"}, template("ace/overview"), _("ACE"))
	page.order = 60
	page.icon = "luci-icon-luci-app-ace"

	-- 地球详情页（点亮国家 / 护照 / 徽章 / 极地打卡）。独立 template 页，
	-- 数据走 api/atlas-detail（读 lifetime.tsv）。order 99 排在设置后面。
	entry({"admin", "services", "ace", "atlas"}, template("ace/atlas_detail"), _("地球详情"), 99)

	entry({"admin", "services", "ace", "settings"}, template("ace/settings"), _("设置"), 10)
	entry({"admin", "services", "ace", "api", "status"}, call("api_status")).leaf = true
	entry({"admin", "services", "ace", "api", "diagnose"}, call("api_diagnose")).leaf = true
	entry({"admin", "services", "ace", "api", "probe"}, call("api_probe")).leaf = true
	entry({"admin", "services", "ace", "api", "quality"}, call("api_quality")).leaf = true
	entry({"admin", "services", "ace", "api", "traffic"}, call("api_traffic")).leaf = true
	entry({"admin", "services", "ace", "api", "mem"}, call("api_mem")).leaf = true
	entry({"admin", "services", "ace", "api", "health"}, call("api_health")).leaf = true
	entry({"admin", "services", "ace", "api", "action"}, call("api_action")).leaf = true
	entry({"admin", "services", "ace", "api", "log"}, call("api_log")).leaf = true
	entry({"admin", "services", "ace", "api", "settings"}, call("api_settings")).leaf = true
	entry({"admin", "services", "ace", "api", "save"}, call("api_save")).leaf = true
	entry({"admin", "services", "ace", "api", "core"}, call("api_core")).leaf = true
	entry({"admin", "services", "ace", "api", "geo"}, call("api_geo")).leaf = true
	entry({"admin", "services", "ace", "api", "vpn"}, call("api_vpn")).leaf = true
	entry({"admin", "services", "ace", "api", "led"}, call("api_led")).leaf = true
	entry({"admin", "services", "ace", "api", "atlas"}, call("api_atlas")).leaf = true
	-- 地球详情页：detail 读 lifetime.tsv 聚合（只读 GET），stamp 极地打卡
	-- （写 POST+CSRF）。不嵌套在 api/atlas 下——它已是 leaf，LuCI 不允 leaf
	-- 再挂子节点，平级命名避免 dispatcher 冲突。
	entry({"admin", "services", "ace", "api", "atlas-detail"}, call("api_atlas_detail")).leaf = true
	entry({"admin", "services", "ace", "api", "atlas-stamp"}, call("api_atlas_stamp")).leaf = true
	entry({"admin", "services", "ace", "api", "atlas-quest"}, call("api_atlas_quest")).leaf = true
	entry({"admin", "services", "ace", "api", "atlas-gt"}, call("api_atlas_gt")).leaf = true
	entry({"admin", "services", "ace", "api", "atlas-polaris"}, call("api_atlas_polaris")).leaf = true
end

-- ---------------------------------------------------------------- CSRF
-- 写接口统一门槛：必须是 POST，且表单 token 与会话 token 一致。
-- 注意 LuCI 24.10 + luci-compat 下 cbi 的 authsession 桥是坏的，但 dispatcher
-- 的 context.authtoken（登录时写入 session 的 CSRF token）是独立机制，正常可用。
local function csrf_ok()
	if http.getenv("REQUEST_METHOD") ~= "POST" then
		return false
	end
	local ctx = require("luci.dispatcher").context
	local token = ctx and ctx.authtoken or nil
	if not token or token == "" then
		return false
	end
	return (http.formvalue("token") or "") == token
end

local function csrf_deny()
	http.status(403, "Forbidden")
	http.prepare_content("application/json")
	http.write_json({ ok = false, error = "csrf" })
end

local function cursor()
	return require("luci.model.uci").cursor()
end

-- 单引号 shell 转义：所有把 uci/缓存值拼进 sys.call 的地方都必须过这里。
local function shq(s)
	return "'" .. tostring(s):gsub("'", "'\\''") .. "'"
end

-- 端口值虽然 api_save 已校验为 1–65535，但 UCI 可能被手工或外部脚本改坏；
-- 拼进 wget / curl URL 前再兜一层，非法值回退默认，绝不把原始字符串带进 shell。
local function port_or(section, option, default)
	local v = cursor():get("ace", section, option)
	local n = tonumber(v)
	if n ~= nil and n == math.floor(n) and n >= 1 and n <= 65535 then
		return tostring(math.floor(n))
	end
	return default
end

local function read_state()
	local raw = fs.readfile("/etc/ace/state.json")
	if not raw or raw == "" then
		return nil
	end
	local ok, tbl = pcall(function()
		local jsonc = require "luci.jsonc"
		return jsonc.parse(raw)
	end)
	if ok and type(tbl) == "table" then
		return tbl
	end

	local st = {}
	local map = {
		connected = "connected", exit_ip = "exit_ip", country = "country",
		colo = "colo", node_city = "node_city", node_iso = "node_iso", endpoint = "endpoint",
		proto = "proto", mixed_port = "mixed_port", core_pid = "core_pid",
		latency_ms = "latency_ms", started_at = "started_at", tun = "tun",
		family = "family", openvpn_mode = "openvpn_mode",
		openvpn_region = "openvpn_region", exit_countries = "exit_countries",
	}
	for key in pairs(map) do
		local v = raw:match('"' .. key .. '"%s*:%s*"([^"]*)"')
			or raw:match('"' .. key .. '"%s*:%s*([%w%.%-]+)')
		if v ~= nil then
			if v == "true" then v = true
			elseif v == "false" then v = false
			elseif tonumber(v) then v = tonumber(v) end
			st[key] = v
		end
	end
	return st
end

local function pid_alive(pid)
	pid = tonumber(pid) or 0
	if pid <= 0 then
		return false
	end
	return fs.access("/proc/" .. pid) ~= nil
end

-- RFC3339 → epoch，纯 Lua 实现。之前用 `date -d` 拼 shell，状态文件一旦被
-- 污染就是 root 命令注入，且 busybox 的 -d 对带时区的 ISO 格式支持不齐。
-- 无时区后缀按路由器本地时区算；Z / ±HH:MM 都处理。Go 的 time.Time JSON
-- 序列化带小数秒（cache.json 的 expires_at），这里一并容忍。
local function parse_rfc3339(s)
	local y, mo, d, h, mi, sec, tz =
		s:match("^(%d%d%d%d)-(%d%d)-(%d%d)T(%d%d):(%d%d):(%d%d)(%.%d+)?([Z%+%-][%d:+]*)$")
	if not y then
		return nil
	end
	local t = os.time({ year = tonumber(y), month = tonumber(mo), day = tonumber(d),
		hour = tonumber(h), min = tonumber(mi), sec = tonumber(sec), isdst = false })
	if not t then
		return nil
	end
	if tz and tz ~= "Z" then
		local sign, oh, om = tz:match("^([%+%-])(%d%d):(%d%d)$")
		if sign then
			local off = tonumber(oh) * 3600 + tonumber(om) * 60
			t = t - (sign == "+" and off or -off)
		end
	end
	return t
end

-- ---------------------------------------------------------------- 内核
-- 引擎的查找顺序：uci 指定路径 → /etc/ace/core/mihomo → 下载（内嵌 SHA256 校验）。
-- 界面照这个顺序判断，避免「界面说就绪、引擎却找不到」。
local CORE_DIR = "/etc/ace/core"
local CORE_FLAG = "/var/run/ace-core-installing"
local CORE_LOG = "/var/log/ace-core.log"
-- 分流数据（geosite.dat / geoip.metadb）：bypass 分流的前提，缺了引擎连接前
-- 会自动补下；这里只负责把现状报给界面、接「手动更新」按钮。
local GEO_FLAG = "/var/run/ace-geo-installing"
local GEO_LOG = "/var/log/ace-geo.log"
-- VPN Gate 节点缓存：设置页「刷新节点」按钮走引擎的 vpn-refresh 子命令，
-- 只重写 /etc/ace/vpngate-nodes-v2.json，不碰连接。1MB 的缓存不适合轮询解析，
-- 引擎刷新完把一行精简 JSON（count/countries/at）落到 VPN_STAT，界面只读它。
local VPN_FLAG = "/var/run/ace-vpn-refreshing"
local VPN_LOG = "/var/log/ace-vpn-refresh.log"
local VPN_STAT = "/var/run/ace-vpn-stat.json"
local VPN_CACHE = "/etc/ace/vpngate-nodes-v2.json"
-- 出口下拉用的国家级汇总（最快延迟 / 是否有家宽节点）。api_status 每 2.5s
-- 被轮询一次，不能直接解析 1MB 节点缓存；按缓存 mtime + 5 分钟 TTL 压成小 JSON。
local VPN_COUNTRIES = "/var/run/ace-vpn-countries.json"
-- probe 结果按 (path, size, mtime) 缓存：一次 probe 要跑八次 mihomo -t（约 3 秒），
-- 而 api_status 每 2.5 秒被轮询一次，不缓存等于把 CPU 钉在配置解析上。
local PROBE_CACHE = "/var/run/ace-probe.json"
-- 缓存有效期。内核能力本身不会变，但 probe 顺带查的「官方最新版」会变，
-- 6 小时重探一次足够，也不会让设置页每分钟跑一遍配置测试。
local PROBE_TTL = 6 * 3600

-- 出口国家下拉的辅助数据：每个国家的最快延迟（lat）和是否有家宽节点
-- （home）。节点缓存约 1MB，轮询时不能反复解析，所以按源文件 mtime 命中
-- 一份几百字节的汇总；刷新节点后 mtime 变了会自动重算。
-- 延迟来源随 TUN 状态切换：ace0 存在时本机发起的 TCP 探测被 gvisor TUN
-- 当场接受 SYN，latency_ms 全是 1–5ms 假值，必须用 VPN Gate 自报 ping_ms
-- （est=true，前端加 ~ 标明）；TUN 没开时 latency_ms 才是真实握手时间。
-- TUN 状态也进缓存键——刚连上/刚断开不能沿用 5 分钟前的旧口径。
local function vpn_country_stats()
	local st = fs.stat(VPN_CACHE)
	if not st then return nil end
	local src = tonumber(st.mtime) or 0
	local tun_on = fs.access("/sys/class/net/ace0") and 1 or 0
	local raw = fs.readfile(VPN_COUNTRIES)
	if raw and raw ~= "" then
		local ok, t = pcall(function() return require("luci.jsonc").parse(raw) end)
		if ok and type(t) == "table" and type(t.countries) == "table"
			and tonumber(t.src_mtime or 0) == src and tonumber(t.tun or 0) == tun_on
			and (os.time() - (t.at or 0)) < 300 then
			return t.countries
		end
	end
	raw = fs.readfile(VPN_CACHE)
	if not raw or raw == "" then return nil end
	local ok, data = pcall(function() return require("luci.jsonc").parse(raw) end)
	if not ok or type(data) ~= "table" or type(data.nodes) ~= "table" then return nil end
	local out = {}
	for _, n in ipairs(data.nodes) do
		local cc = string.upper(tostring(n.country_short or n.cc or ""))
		if #cc == 2 then
			local e = out[cc] or { lat = 0, home = false, nodes = 0, est = false }
			e.nodes = e.nodes + 1
			local lat
			if tun_on == 1 then
				lat = tonumber(n.ping_ms or 0) or 0
				if lat > 0 then e.est = true end
			else
				lat = tonumber(n.latency_ms or 0) or 0
			end
			if lat > 0 and (e.lat == 0 or lat < e.lat) then e.lat = lat end
			if n.class == "residential" then e.home = true end
			out[cc] = e
		end
	end
	if not next(out) then return nil end
	local parts = {}
	for cc, e in pairs(out) do
		parts[#parts + 1] = string.format('"%s":{"lat":%d,"home":%s,"nodes":%d,"est":%s}',
			cc, e.lat, e.home and "true" or "false", e.nodes, e.est and "true" or "false")
	end
	fs.writefile(VPN_COUNTRIES, string.format('{"src_mtime":%d,"tun":%d,"at":%d,"countries":{%s}}',
		src, tun_on, os.time(), table.concat(parts, ",")))
	return out
end

-- 是否是一个可执行文件：返回字节数，不是就返回 nil。
-- 不能用 st.mode 判断——这台 ImmortalWrt 的 nixio 精简编译里 stat().mode 是 nil
-- （真机实测），只能靠 fs.access(p, "x") 问系统。
local function is_exe(p)
	if not p or p == "" then
		return nil
	end
	local st = fs.stat(p)
	if not st or st.type ~= "reg" then
		return nil
	end
	if not fs.access(p, "x") then
		return nil
	end
	return st.size or 0
end

-- 内核能力：这个二进制能不能跑 OpenVPN 出站。
-- 「内核存在」和「内核支持 OpenVPN 出站」是两件事：ImmortalWrt 24.10 自带的
-- mihomo v1.19.12 接受全部 WARP 协议，但拒绝 type: openvpn，连接时看起来像
-- 节点问题（握手失败/速度为零），实际上是内核太旧。用引擎自己的 probe 问一次。
local function core_probe(path, size)
	local st = fs.stat(path)
	local mtime = st and (st.mtime or 0) or 0
	local cached = nil
	local raw = fs.readfile(PROBE_CACHE)
	if raw and raw ~= "" then
		local ok, t = pcall(function() return require("luci.jsonc").parse(raw) end)
		-- TTL 只用来让 latest 跟上新发布：命中条件里除了内核文件指纹，还要
		-- 看这份缓存有多旧。没有 TTL 的话，第一次探测把 latest 定死，
		-- 上游发了新版本界面也永远说「已是最新」。
		if ok and type(t) == "table" and t.path == path and t.size == size
			and t.mtime == mtime and (os.time() - (t.at or 0)) < PROBE_TTL then
			cached = t
		end
	end
	if cached then
		return cached
	end

	local out = sys.exec("/usr/bin/ace-engine probe -core " .. shq(path) .. " 2>/dev/null")
	local res = { path = path, size = size, mtime = mtime, at = os.time(),
		openvpn = false, version = "", latest = "" }
	if out and out ~= "" then
		local ok, t = pcall(function() return require("luci.jsonc").parse(out) end)
		if ok and type(t) == "table" then
			res.openvpn = t.openvpn == true
			res.version = t.version or ""
			res.proto = t.proto
			res.latest = t.latest or ""
		end
	end
	fs.writefile(PROBE_CACHE, require("luci.jsonc").stringify(res) .. "\n")
	return res
end

-- "1.19.9" < "1.19.32"：按段比数字，不能按字符串比（否则 9 > 32）。
local function ver_lt(a, b)
	local function parts(v)
		local t = {}
		for n in tostring(v):gmatch("%d+") do t[#t + 1] = tonumber(n) end
		return t
	end
	local x, y = parts(a), parts(b)
	for i = 1, math.max(#x, #y) do
		local l, r = x[i] or 0, y[i] or 0
		if l ~= r then
			return l < r
		end
	end
	return false
end

local function core_state()
	local c = cursor()
	local want = c:get("ace", "main", "core") or ""
	-- run.sh 在 core 为空时用 /usr/bin/mihomo，这里保持同一套默认
	if want == "" then
		want = "/usr/bin/mihomo"
	end
	-- 顺序必须和引擎一致：EnsureBinary 先看 <home>/core/mihomo（下载版），
	-- 再回落到 -core 指定的路径。反过来的话界面会说「用着系统版」，
	-- 实际跑的是下载版，版本能力对不上。
	local dl = CORE_DIR .. "/mihomo"
	local sz = is_exe(dl)
	local st
	if sz then
		st = { ok = true, path = dl, src = "downloaded", size = sz, want = want }
	else
		sz = is_exe(want)
		if sz then
			st = { ok = true, path = want, src = "system", size = sz }
		else
			return { ok = false, path = dl, src = "none", size = 0, want = want }
		end
	end
	local p = core_probe(st.path, st.size)
	st.version = p.version
	st.openvpn = p.openvpn
	st.latest = p.latest or ""
	-- 「有更新」只按引擎查到的官方最新版判断：装上的是系统版 1.19.12 就是有，
	-- 已经是 1.19.32 就没有。两个都空（网络不通、API 取不到）时不提示，
	-- 绝不因为查不到就说「有新版本」。
	st.update = (st.version ~= "" and st.latest ~= "" and ver_lt(st.version, st.latest)) and true or false
	-- 旧内核缺的不止 OpenVPN：MASQUE 出站也是 v1.19.2x 之后才有。界面据此
	-- 提前说清「这个协议在现内核上跑不起来」，而不是让人对着握手失败猜。
	st.proto = p.proto
	return st
end

-- 分流数据状态：geosite.dat + geoip.metadb 两个都在（≥512KB）才算就绪。
-- 大小门槛与引擎 geoDataReady 的判据保持一致，避免「界面说就绪、引擎说缺」。
--
-- 版本来源两种，不能混为一谈：geoip.metadb 内部有 build_epoch（真实的数据库
-- 构建日期），geosite.dat 是纯 protobuf 域名列表、文件里没有版本字段，只能
-- 显示下载日期。哪一种归哪一种由引擎的 version_note 说明，界面照实展示。
local GEO_MIN = 512 * 1024
local GEO_INFO_CACHE = "/tmp/ace-geo-info.json"
local GEO_NAMES = { "geosite.dat", "geoip.metadb" }

-- 用「大小@mtime」当缓存键：文件没变就不必再起进程解析。
local function geo_files_key()
	local parts = {}
	for _, n in ipairs(GEO_NAMES) do
		local st = fs.stat(CORE_DIR .. "/" .. n)
		if st then
			parts[#parts + 1] = tostring(st.size or 0) .. "@" .. tostring(st.mtime or 0)
		else
			parts[#parts + 1] = "-"
		end
	end
	return table.concat(parts, "|")
end

local function geo_version_info()
	local key = geo_files_key()
	local raw = fs.readfile(GEO_INFO_CACHE)
	if raw then
		local k, body = raw:match("^(.-)\n(.*)$")
		if k == key and body then
			local ok, obj = pcall(function() return require("luci.jsonc").parse(body) end)
			if ok and type(obj) == "table" and type(obj.files) == "table" then
				return obj
			end
		end
	end
	local out = sys.exec("/usr/bin/ace-engine geo -info -dir " .. CORE_DIR .. " 2>/dev/null") or ""
	local ok, obj = pcall(function() return require("luci.jsonc").parse(out) end)
	if ok and type(obj) == "table" and type(obj.files) == "table" then
		fs.writefile(GEO_INFO_CACHE, key .. "\n" .. out)
		return obj
	end
	return nil
end

local function geo_state()
	local seen = {}
	local info = geo_version_info()
	if info then
		for _, f in ipairs(info.files) do
			if type(f) == "table" and f.name then
				seen[f.name] = f
			end
		end
	end

	local files, ok = {}, true
	for _, name in ipairs(GEO_NAMES) do
		local st = fs.stat(CORE_DIR .. "/" .. name)
		local size = (st and st.type == "reg") and (st.size or 0) or 0
		local present = size >= GEO_MIN
		if not present then
			ok = false
		end
		local v = seen[name] or {}
		files[#files + 1] = {
			name = name,
			present = present and true or false,
			size = size,
			version = (present and v.version) or "",
			version_note = v.version_note or "",
		}
	end
	return {
		ok = ok,
		files = files,
		-- 老界面字段，保留兼容
		site_size = files[1].present and files[1].size or nil,
		ip_size = files[2].present and files[2].size or nil,
	}
end

function api_status()
	local st = read_state() or {}
	local running = st.connected and pid_alive(st.core_pid)
	local tun_up = fs.access("/sys/class/net/ace0") ~= nil
	-- ubus 调用本身永远成功，得看返回体里有没有这个服务才算数。
	-- 按 name 过滤：全量列表约 8.9KB，过滤后 366B，2.5s 轮询一次没必要拉全量；
	-- 真机验证过过滤结果里仍有 "ace" 这个 key，判定语义不变。
	local svc = (sys.exec("ubus call service list '{\"name\":\"ace\"}' 2>/dev/null") or ""):find('"ace"', 1, true) ~= nil

	-- start/stop 在 init.d 里同步跑(含 dnsmasq/防火墙),期间写 /var/run/ace.pending
	-- (内容 up 或 down)告诉界面「正在朝某方向走」。这里读它,并顺手清掉已经落到
	-- 目标态的过期标记(进程异常退出后标记不自己清,靠状态回落来兜底)。
	local pending = ""
	local pf = "/var/run/ace.pending"
	local praw = fs.readfile(pf)
	if praw then
		pending = (praw:match("^(%a+)%s*$") or ""):lower()
		if pending ~= "up" and pending ~= "down" then
			pending = ""
		end
	end
	-- 服务已经不在了（被 stop、或 start 中途失败/被并发 restart 杀掉）却还留着
	-- pending=up：界面永远停在「正在连接」，而且 action=start 会把它当 noop。
	-- running/tun_up/ubus 里有 ace 实例，任一为真说明还在朝目标走；都不成立 =
	-- 残留，清掉让界面回落。（不拿「有 connect 进程」当判据：命令行里恰好带
	-- 这串字符的无关 shell 也会被 pgrep -f 命中，反而把残留留成死锁。）
	if pending == "down" and (not running and not tun_up) then
		fs.remove(pf)
		pending = ""
	elseif pending == "up" and running then
		fs.remove(pf)
		pending = ""
	elseif pending == "up" and not (tun_up or svc) then
		fs.remove(pf)
		pending = ""
	end

	local out = {
		connected = running and true or false,
		pending = pending ~= "" and pending or nil,
		service = svc,
		tun_up = tun_up,
		exit_ip = st.exit_ip or "",
		country = st.country or "",
		city = st.node_city or "",
		colo = st.colo or "",
		node_iso = st.node_iso or "",
		endpoint = st.endpoint or "",
		proto = st.proto or "",
		latency = st.latency_ms or 0,
		started_at = st.started_at or "",
		openvpn = st.openvpn_mode and true or false,
		openvpn_region = st.openvpn_region or "",
		exit_countries = st.exit_countries or "",
		core_pid = st.core_pid or 0,
	}

	-- 「本机 IP」卡片：桌面端显示的是本机局域网地址，路由器上对应 br-lan
	local lan = sys.exec("ip -4 addr show br-lan 2>/dev/null")
	out.lan_ip = (lan or ""):match("inet%s+([%d%.]+)") or ""

	-- 流量速率/累计：mihomo 控制接口只听 127.0.0.1 且无 secret，由本进程
	-- （root）代查。速率由前端用两次轮询的总量差算，后端不做有状态缓存。
	local aport = port_or("main", "api_port", "9090")
	-- 未连接时 mihomo 没在跑，这个请求只会白等 2s 超时，前端也不展示流量；
	-- 连接态翻转后的第一帧 running 就已为真，不会漏掉刚开始的累计量。
	local conn
	if running then
		conn = sys.exec("wget -q -T 2 -O- http://127.0.0.1:" .. aport .. "/connections 2>/dev/null")
	end
	if conn and conn ~= "" then
		local ok, cj = pcall(function()
			return require("luci.jsonc").parse(conn)
		end)
		if ok and type(cj) == "table" then
			out.up_total = tonumber(cj.uploadTotal) or 0
			out.down_total = tonumber(cj.downloadTotal) or 0
		end
	end

	-- 内核状态：引擎的查找顺序是「uci 里指定的路径 → /etc/ace/core/mihomo → 下载」，
	-- 界面按同样顺序判断，才不会出现「界面说就绪、引擎却找不到」。
	out.core = core_state()
	out.core_installing = fs.access(CORE_FLAG) and true or false
	-- 失败原因（下载不通、校验不过）直接给一行，别让人对着转圈猜
	if out.core_installing or not out.core.ok then
		out.core_log = (sys.exec("tail -n 1 " .. CORE_LOG .. " 2>/dev/null") or ""):gsub("%s+$", "")
	end

	-- 分流数据状态与下载进度
	out.geo = geo_state()
	out.geo_installing = fs.access(GEO_FLAG) and true or false
	if out.geo_installing then
		out.geo_log = (sys.exec("tail -n 1 " .. GEO_LOG .. " 2>/dev/null") or ""):gsub("%s+$", "")
		-- 引擎走 .part → rename，下载完成前旧文件原封不动，版本照常可显示；
		-- .part 的大小就是已下载字节。镜像 403 换源时 part 会删除重建，
		-- 界面上数字回落属正常，不是丢了进度。
		local prog = {}
		for _, name in ipairs(GEO_NAMES) do
			local st = fs.stat(CORE_DIR .. "/" .. name .. ".part")
			if st and st.type == "reg" and (st.size or 0) > 0 then
				prog[name] = st.size
			end
		end
		if next(prog) ~= nil then
			out.geo.downloading = prog
		end
	end

	-- 启动前预检提示（流卸载冲突 / DNS 自举失败），由 init.d 写进 /var/run/ace-preflight
	local pre = fs.readfile("/var/run/ace-preflight")
	if pre and pre ~= "" then
		local list = {}
		for line in pre:gmatch("[^\r\n]+") do
			list[#list + 1] = line
		end
		if #list > 0 then
			out.preflight = list
		end
	end

	-- 会话时长由前端算不划算：这里直接给秒数
	if out.started_at ~= "" then
		local then_ = parse_rfc3339(out.started_at)
		if then_ then
			out.uptime = os.time() - then_
			if out.uptime < 0 then
				out.uptime = nil
			end
		end
	end

	-- 出口下拉的国家统计（最快延迟 / 家宽标记），两处下拉共用这一份
	out.vpn_countries = vpn_country_stats()

	http.prepare_content("application/json")
	http.write_json(out)
end

-- 一键诊断：只读体检，绝不改任何运行状态。
-- 设计约束（事故后定死）：这个函数里没有 sys.call 写操作、没有 init.d、
-- 不碰 TUN / 路由 / DNS / 连接。全部是 stat / cat / 查询命令，点一百次
-- 也不会断网——上次「试一下」把全屋搞崩的教训就在这里。
-- 每项给 { ok = bool, label, detail }，前端照着着色，不做二次判断。
function api_diagnose()
	local rows = {}
	local function add(ok, label, detail)
		rows[#rows + 1] = { ok = ok and true or false, label = label, detail = detail or "" }
	end

	local st = read_state() or {}

	-- 1. 内核是否可用（复用 core_state，探测结果有缓存，不会卡住页面）
	local core = core_state()
	add(core.ok, "内核文件",
		core.ok and (core.version ~= "" and "v" .. core.version .. " · " .. core.path or core.path)
			or "未找到可执行的 mihomo，点连接会失败")

	-- 2. 内核能力：当前开的出口，内核是否支持
	local want_ovpn = (cursor():get("ace", "main", "openvpn") or "0") == "1"
	if want_ovpn then
		add(core.openvpn == true, "OpenVPN 出口能力",
			core.openvpn and "内核支持 type: openvpn 出站"
				or "内核不支持 OpenVPN 出站，需 v1.19.32+；当前点连接会在握手阶段失败")
	end

	-- 3. 服务与核心进程
	local running = st.connected and pid_alive(st.core_pid)
	add(running == true, "服务状态",
		running and "会话在线（核心 pid " .. tostring(st.core_pid) .. "）"
			or (st.connected and "状态文件说已连接，但核心进程不在 —— 异常，建议断开重连"
				or "未连接（正常空闲态）"))

	-- 4. TUN 设备：连着的时候 ace0 应该在
	local tun_up = fs.access("/sys/class/net/ace0") ~= nil
	if running then
		add(tun_up, "TUN 设备",
			tun_up and "ace0 已建立" or "ace0 不存在，但会话标记在线 —— 检查是否走了纯代理模式")
	end

	-- 5. 控制器可达：mihomo 的本地 API 是数据面的晴雨表
	local aport = port_or("main", "api_port", "9090")
	local conn = sys.exec("wget -q -T 2 -O- http://127.0.0.1:" .. aport .. "/connections 2>/dev/null")
	local ctl_ok = conn and conn ~= ""
	add(ctl_ok and true or false, "本地控制器",
		ctl_ok and "mihomo 控制接口响应正常（port " .. aport .. "）"
			or "控制接口无响应 —— 空闲未连接时属正常，已连接时说明核心可能卡住")

	-- 6. DNS 现状：只读取 UCI 的 dnsmasq 上游，看是否还挂在内核的 7874 上。
	--    接管写在 dhcp.@dnsmasq[0].server，不在 /etc/resolv.conf，读错文件会误报。
	local upstream = sys.exec("uci -q get dhcp.@dnsmasq[0].server 2>/dev/null") or ""
	local dns_hijack = upstream:find("127%.0%.0%.1#7874", 1, true) ~= nil
	add(true, "DNS 配置（只读）",
		dns_hijack and "dnsmasq 上游指向 127.0.0.1#7874，DNS 正由内核接管"
			or "dnsmasq 上游为系统默认（直连态；断开后应为此状态）")

	-- 7. 出口链路摘要
	if running then
		local ep = st.endpoint or ""
		local chain = st.openvpn_mode
			and ("WARP " .. ep .. " → VPN Gate " .. (st.openvpn_region or ""))
			or ("WARP " .. ep)
		add(true, "当前链路", chain)
	end

	http.prepare_content("application/json")
	http.write_json({ rows = rows, at = os.time() })
end

-- 一键测「是不是真能出国」。和 api_diagnose 一样是只读体检：
-- 只发 HTTP 请求、读状态文件，不碰 TUN / 路由 / DNS / 连接。
-- 三个国外站 + 一个国内对照；国内对照必须通而国外站不通，就是没接管成功。
-- 探测从路由器发出，和 LAN 客户端走同一条 TUN 数据面，所以能代表整屋。
-- 四个 curl 并发跑：串行的话晚高峰单个站 10s 超时，四次要等 40s。
-- 计时拆成四段：总耗时 / TLS 握手 / 首包等待 / DNS。桌面实测握手占境外请求 61%，
-- 只报 total 会把「节点 RTT 高」误读成「带宽慢」，加带宽永远治不好。
-- 老版本 busybox curl 可能没有 time_appconnect：解析时兜底为 0，前端不显示该段。
local PROBE_TARGETS = {
	{ key = "youtube", label = "YouTube", url = "https://www.youtube.com/generate_204" },
	{ key = "google",   label = "Google",  url = "https://www.google.com/generate_204" },
	{ key = "github",   label = "GitHub",  url = "https://github.com/robots.txt" },
	{ key = "baidu",    label = "国内对照", url = "https://www.baidu.com" },
}
local PROBE_TIMEOUT = 10

function api_probe()
	local cmds, files = {}, {}
	for _, t in ipairs(PROBE_TARGETS) do
		local f = "/tmp/ace-probe-" .. t.key
		files[#files + 1] = f
		cmds[#cmds + 1] = "curl -s -m " .. PROBE_TIMEOUT .. " -o /dev/null"
			.. " -w '%{http_code} %{time_total} %{time_appconnect} %{time_starttransfer} %{time_namelookup}'"
			.. " '" .. t.url .. "' > '" .. f .. "' 2>/dev/null &"
	end
	sys.exec("rm -f " .. table.concat(files, " ") .. "; " .. table.concat(cmds, " ") .. " wait")

	local rows, foreign_ok = {}, 0
	for _, t in ipairs(PROBE_TARGETS) do
		local raw = fs.readfile("/tmp/ace-probe-" .. t.key) or ""
		-- 五段格式；老 curl 只输出前两段，后三段兜底 0（前端据此不显示）
		local code_s, total_s, tls_s, first_s, dns_s =
			raw:match("^(%d+)%s+([%d%.]+)%s+([%d%.]+)%s+([%d%.]+)%s+([%d%.]+)")
		if not code_s then
			code_s, total_s = raw:match("^(%d+)%s+([%d%.]+)")
		end
		local code = tonumber(code_s) or 0
		local ms = total_s and math.floor(tonumber(total_s) * 1000 + 0.5) or 0
		local ok = code >= 200 and code < 400
		if t.key ~= "baidu" and ok then foreign_ok = foreign_ok + 1 end
		-- 首包等待 = 从建连完成到收到第一个字节，包含服务端响应；握手不计入
		local tls_ms = tls_s and math.floor(tonumber(tls_s) * 1000 + 0.5) or 0
		local wait_ms = (first_s and tls_s)
			and math.floor((tonumber(first_s) - tonumber(tls_s)) * 1000 + 0.5) or 0
		if wait_ms < 0 then wait_ms = 0 end
		local dns_ms = dns_s and math.floor(tonumber(dns_s) * 1000 + 0.5) or 0
		rows[#rows + 1] = {
			key = t.key, label = t.label, ok = ok,
			code = code, ms = ms, url = t.url,
			tls_ms = tls_ms, wait_ms = wait_ms, dns_ms = dns_ms,
		}
	end
	-- 瓶颈判定：取境外站里握手耗时最大的那个。握手 > 0.5s 且占该站总耗时一半以上，
	-- 才认定 RTT 瓶颈；否则握手只是小头，不该误导用户去换节点。
	-- 握手数据全为 0（老 curl 不支持）时返回 unknown，前端不显示推断。
	local worst, bottleneck = nil, "unknown"
	for _, r in ipairs(rows) do
		if r.key ~= "baidu" and r.tls_ms > 0 and (not worst or r.tls_ms > worst.tls_ms) then
			worst = r
		end
	end
	if worst then
		if worst.tls_ms >= 500 and worst.tls_ms * 2 >= worst.ms then
			bottleneck = "rtt"
		elseif worst.wait_ms >= 800 then
			bottleneck = "server"
		else
			bottleneck = "mixed"
		end
	end
	local st = read_state() or {}
	http.prepare_content("application/json")
	http.write_json({
		rows = rows, foreign_ok = foreign_ok, foreign_total = 3,
		connected = st.connected and true or false,
		exit_ip = st.exit_ip or "", at = os.time(),
		bottleneck = bottleneck,
		bottleneck_ms = worst and worst.tls_ms or 0,
		bottleneck_site = worst and worst.label or "",
	})
end

-- 流量统计（日/周/月/年）：只读 diag.db 的 traffic 表（ace-traffic-sample.sh
-- 每分钟采一次增量）。历史落 SQLite，按「每格一个时间单位」聚合后吐给前端：
--   日 = 本月每天（日历）  周 = 近 12 周（每格一周）
--   月 = 本年 12 个月      年 = 近 5 年（每格一年）
-- 格子自带 label（前端不用碰时区）与周档的 7 天分布 parts。
--
-- 桶起点用整数 epoch：SQLite 的 localtime / weekday 与 Lua 的 os.date 都读
-- 系统 TZ，两边算出同一个值。用字符串时间格式做 key 会按分钟分出上千个桶，
-- 和界面的一格一天/一周对不上。
local TRAFFIC_DB = "/etc/ace/diag.db"
local DAY = 86400
local TRAFFIC_GRID = {
	-- 本地 start of day
	day   = { bucket_sql = "cast(strftime('%s', datetime(ts, 'unixepoch', 'localtime', 'start of day', 'utc')) as integer)" },
	-- 本地周一 0 点：按 wday 回退到所在周的周一（0=周日退 6 天，1=周一退 0 天…）。
	-- 不用 weekday 1：它只改日期不清时间，且遇到周一会退到上一周，和 Lua 侧对不上。
	week  = { bucket_sql = "cast(strftime('%s', datetime(ts, 'unixepoch', 'localtime', 'start of day', '-' || ((cast(strftime('%w', ts, 'unixepoch', 'localtime') as integer) + 6) % 7) || ' days', 'utc')) as integer)" },
	month = { bucket_sql = "cast(strftime('%s', datetime(ts, 'unixepoch', 'localtime', 'start of month', 'utc')) as integer)" },
	year  = { bucket_sql = "cast(strftime('%s', datetime(ts, 'unixepoch', 'localtime', 'start of year', 'utc')) as integer)" },
}

-- 生成完整格子序列（含无数据的空格，前端直接铺不用补洞）。
local function traffic_buckets(range, now)
	local out, d = {}, os.date("*t", now)
	if range == "day" then
		-- 本月 1 号到月末，每天一格
		local first = os.time({ year = d.year, month = d.month, day = 1, hour = 0, min = 0, sec = 0 })
		local next_first = os.time({ year = d.year, month = d.month + 1, day = 1, hour = 0, min = 0, sec = 0 })
		local t = first
		while t < next_first do
			out[#out + 1] = t
			t = t + DAY
		end
	elseif range == "week" then
		-- 本周一往前 11 周，共 12 格。Lua wday: 1=周日 → 回退 6 天；2=周一 → 0
		local back = (d.wday + 5) % 7
		local monday = os.time({ year = d.year, month = d.month, day = d.day - back, hour = 0, min = 0, sec = 0 })
		local t = monday - 11 * 7 * DAY
		for _ = 1, 12 do
			out[#out + 1] = t
			t = t + 7 * DAY
		end
	elseif range == "month" then
		for m = 1, 12 do
			out[#out + 1] = os.time({ year = d.year, month = m, day = 1, hour = 0, min = 0, sec = 0 })
		end
	else -- year：近 5 年
		for i = 4, 0, -1 do
			out[#out + 1] = os.time({ year = d.year - i, month = 1, day = 1, hour = 0, min = 0, sec = 0 })
		end
	end
	return out
end

local function traffic_label(range, ts)
	if range == "day"   then return os.date("%m/%d", ts) end
	if range == "week"  then return os.date("%m/%d", ts) .. "-" .. os.date("%m/%d", ts + 6 * DAY) end
	if range == "month" then return os.date("%m月", ts) end
	return os.date("%Y", ts)
end

function api_traffic()
	local range = http.formvalue("range") or "day"
	if not TRAFFIC_GRID[range] then range = "day" end
	local cfg = TRAFFIC_GRID[range]
	local now = os.time()
	local starts = traffic_buckets(range, now)
	local first = starts[1] or (now - 400 * DAY)

	local sums, day_sums = {}, {}
	if fs.access(TRAFFIC_DB) then
		-- 多取一周边界，避免起点对齐切掉最左一格的数据。
		local sql = string.format(
			"select %s as b, sum(up_delta), sum(down_delta) from traffic " ..
			"where ts >= %d group by b order by b;",
			cfg.bucket_sql, first - 7 * DAY)
		local raw = sys.exec("sqlite3 -noheader -list '" .. TRAFFIC_DB .. "' \"" .. sql .. "\" 2>/dev/null") or ""
		for line in raw:gmatch("[^\n]+") do
			local b, up, down = line:match("^(%d+)%s*|%s*(%d+)%s*|%s*(%d+)")
			if b and up and down then sums[tonumber(b)] = { tonumber(up), tonumber(down) } end
		end
		-- 周档额外按天聚合一次，给每格的 7 天迷你柱用。
		if range == "week" then
			local dsql = string.format(
				"select %s as b, sum(down_delta) from traffic where ts >= %d group by b order by b;",
				TRAFFIC_GRID.day.bucket_sql, first - 2 * DAY)
			local draw = sys.exec("sqlite3 -noheader -list '" .. TRAFFIC_DB .. "' \"" .. dsql .. "\" 2>/dev/null") or ""
			for line in draw:gmatch("[^\n]+") do
				local b, down = line:match("^(%d+)%s*|%s*(%d+)")
				if b and down then day_sums[tonumber(b)] = tonumber(down) end
			end
		end
	end

	local buckets, total_up, total_down = {}, 0, 0
	for i, ts in ipairs(starts) do
		local v = sums[ts] or { 0, 0 }
		local b = { ts = ts, label = traffic_label(range, ts), up = v[1], down = v[2] }
		if range == "week" then
			-- 该周 7 天的下载分布，按周一到周日固定 7 个槽
			local parts = {}
			for k = 0, 6 do parts[k + 1] = day_sums[ts + k * DAY] or 0 end
			b.parts = parts
		end
		buckets[#buckets + 1] = b
		total_up = total_up + v[1]
		total_down = total_down + v[2]
	end

	-- 日档日历排布要知道 1 号是周几（Lua wday 1=周日 → JS 0=周日）。
	local meta = {}
	if range == "day" then
		meta.startDow = (os.date("*t", first).wday - 1)
		meta.daysInMonth = #starts
	end
	http.prepare_content("application/json")
	http.write_json({ range = range, buckets = buckets, meta = meta,
		total_up = total_up, total_down = total_down, at = now })
end

-- 24h 网络质量曲线：只读 diag.db 的 probe 表（diag_collect.sh 每 30 分钟采一次）。
-- 不碰 TUN/路由/DNS；没有诊断库时返回空 rows，前端整卡隐藏。
local QUALITY_DB = "/etc/ace/diag.db"
local QUALITY_SITES = {
	{ key = "youtube", label = "YouTube", color = "#199d55" },
	{ key = "google",  label = "Google",  color = "#0e86c0" },
	{ key = "github",  label = "GitHub",  color = "#d97a1a" },
	{ key = "baidu",   label = "国内对照", color = "#7a8089" },
}

function api_quality()
	local rows = {}
	if fs.access(QUALITY_DB) then
		local raw = sys.exec(
			"sqlite3 -noheader -list '" .. QUALITY_DB .. "'"
			.. " \"select ts, site, total_ms from probe where ts > strftime('%s','now') - 86400 order by ts;\" 2>/dev/null") or ""
		-- sqlite3 -list 的字段分隔符是 | 不是制表符，解析按 | 来
		for line in raw:gmatch("[^\n]+") do
			local ts, site, ms = line:match("^(%d+)%s*[|%t]+%s*(%S+)%s*[|%t]+%s*(%d+)")
			if ts and site and ms then
				rows[#rows + 1] = { ts = tonumber(ts), site = site, ms = tonumber(ms) }
			end
		end
	end
	local sites = {}
	for _, s in ipairs(QUALITY_SITES) do
		sites[#sites + 1] = s
	end
	http.prepare_content("application/json")
	http.write_json({ sites = sites, rows = rows, at = os.time() })
end

-- ACE 内存占用：只读 /proc 的 VmRSS + 自建 RRD 的 24h 历史。
-- 采样由 /usr/bin/ace-mem-sample.sh 每分钟写 RRD，本接口不写任何文件，
-- 也不碰连接 / 路由 / DNS。曲线压到约 96 点，够画一条平滑的 24h 走势。
local ACE_MEM_RRD = "/opt/statistics-rrd/ace-mem.rrd"

local function mem_rss_kb(pid)
	local f = io.open("/proc/" .. pid .. "/status", "r")
	if not f then return 0 end
	local s = f:read("*a"); f:close()
	return tonumber(s:match("VmRSS:%s+(%d+)%s+kB")) or 0
end

local function cmdline_of(pid)
	local f = io.open("/proc/" .. pid .. "/cmdline", "rb")
	if not f then return "" end
	local s = f:read("*a") or ""; f:close()
	return (s:gsub("%z", " "))
end

local function ace_mem_current()
	local r = { core = 0, connect = 0, guard = 0 }
	-- 直接遍历 /proc/*/comm：BusyBox pgrep -x 在这台机器上匹配不到 comm。
	for pid in fs.dir("/proc") do
		if pid:match("^%d+$") then
			local f = io.open("/proc/" .. pid .. "/comm", "r")
			local name = f and (f:read("*l") or "") or ""
			if f then f:close() end
			local c = cmdline_of(pid)
			if name == "ace-engine" then
				local key = c:find("guard", 1, true) and "guard"
					or (c:find("connect", 1, true) and "connect" or nil)
				if key then r[key] = r[key] + mem_rss_kb(pid) end
			elseif name == "mihomo" and c:find("ace", 1, true) then
				r.core = r.core + mem_rss_kb(pid)
			end
		end
	end
	r.current = r.core + r.connect + r.guard
	return r
end

local function ace_mem_series()
	local pts = {}
	local p = io.popen("rrdtool fetch " .. ACE_MEM_RRD .. " AVERAGE --start -86400 2>/dev/null")
	if not p then return pts end
	for line in p:lines() do
		local ts, v = line:match("(%d+):%s+([%d.eE+-]+)")
		if ts and v and v ~= "nan" then
			pts[#pts+1] = { tonumber(ts), tonumber(v) }
		end
	end
	p:close()
	if #pts <= 96 then return pts end
	local out, step, i = {}, #pts / 96, 1
	while i <= #pts do
		out[#out+1] = pts[math.floor(i)]
		i = i + step
	end
	-- 抽样可能跳过最后一个点，补上它，保证曲线尾巴是「现在」
	if out[#out] ~= pts[#pts] then out[#out+1] = pts[#pts] end
	return out
end

function api_mem()
	local cur = ace_mem_current()
	local mi = fs.readfile("/proc/meminfo") or ""
	local total = tonumber(mi:match("MemTotal:%s+(%d+)")) or 0
	http.prepare_content("application/json")
	http.write_json({
		current = cur.current,
		core = cur.core,
		connect = cur.connect,
		guard = cur.guard,
		total = total,
		series = ace_mem_series(),
		at = os.time()
	})
end

-- 出口健康探测：只读。经 mihomo 的 mixed-port 请求一个小响应（gstatic 204），
-- 用真实数据面往返时间判断出口是不是「连着但走不动」。这是 api_status 里
-- latency_ms 给不了的信号 —— 那个是建链时测的端点 ping，是死值。
-- 缓存 20 秒到 /var/run，避免前端 2.5s 轮询把外网请求打爆；未连接不探测。
local HEALTH_CACHE = "/var/run/ace-health.json"
local HEALTH_TTL = 20
local function ace_health()
	local st = read_state() or {}
	local running = st.connected and pid_alive(st.core_pid)
	if not running then
		return { state = "idle", level = "idle", ms = 0, at = os.time() }
	end

	local now = os.time()
	local cached = fs.readfile(HEALTH_CACHE)
	if cached then
		local ok, data = pcall(function() return require("luci.jsonc").parse(cached) end)
		if ok and type(data) == "table" and data.at and (now - tonumber(data.at)) < HEALTH_TTL then
			return data
		end
	end

	-- mixed_port / api_port 都可在设置页改，必须读实际值，不能写死 7890。
	local aport = port_or("main", "api_port", "9090")
	local mport = port_or("main", "mixed_port", "7890")
	-- %{http_code} 204 说明真从出口拿到了响应；time_total 是含握手的完整往返。
	local probe = sys.exec("curl -x http://127.0.0.1:" .. mport .. " -m 12 -sS -o /dev/null "
		.. "-w '%{http_code} %{time_total}' https://www.gstatic.com/generate_204 2>/dev/null")
	local code, secs = tostring(probe or ""):match("^(%d+)%s+([%d%.]+)")
	local ms = 0
	local level, state
	if code == "204" and secs then
		ms = math.floor(tonumber(secs) * 1000 + 0.5)
		-- 真机基线：通畅 1.1–2.3s；故障时 5–6s 或直接超时。
		-- 3.5s 起判拥塞，避开正常抖动误报；5s 起判无响应。
		if ms >= 5000 then
			level, state = "bad", "出口无响应"
		elseif ms >= 3500 then
			level, state = "warn", "出口拥塞"
		else
			level, state = "ok", "出口通畅"
		end
	else
		-- 探测失败：可能是外网抖动，也可能是隧道真断了，一律按最坏显示。
		level, state = "bad", "出口无响应"
	end

	local out = { state = state, level = level, ms = ms, at = now }
	fs.writefile(HEALTH_CACHE, require("luci.jsonc").stringify(out))
	return out
end

function api_health()
	http.prepare_content("application/json")
	http.write_json(ace_health())
end

function api_action()
	if not csrf_ok() then
		return csrf_deny()
	end

	local action = http.formvalue("action") or ""

	-- 清日志单独处理：run.sh 用 >> 打开日志文件，截断而不删除才能保住
	-- 同一个 inode，正在写日志的内核/看门狗不会因为文件消失而丢日志。
	-- 三个文件都要截：api_log 显示时 /var/log/ace.log 为空会 fallback 到
	-- /etc/ace/ace.log，只清前者的话老日志立刻"复活"。
	-- 服务事件走 logread 环形缓冲，没有定点删除接口，改用时间水位过滤：
	-- 记下清除时刻，api_log 读 logread -t 时丢掉水位之前的条目。
	if action == "clearlog" then
		sys.call(": > /var/log/ace.log; : > /var/log/ace-watchdog.log; : > /etc/ace/ace.log")
		local wf = io.open("/tmp/ace-log-clear-ts", "w")
		if wf then wf:write(tostring(os.time())); wf:close() end
		http.prepare_content("application/json")
		http.write_json({ ok = true, action = action })
		return
	end

	local allowed = { start = true, stop = true, restart = true }
	if not allowed[action] then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "unknown action" })
		return
	end

	-- 已连接 / 正在连接时再点「连接」直接返回，不推倒重来：init.d 的
	-- start_service 会先 kill guard/connect、disconnect、kill core 再整条重建
	-- （慢网下 2 分钟级）。旧标签页、连续点击或状态未及时刷新都会误触发，
	-- 用户看到的就是「点连接没反应然后一直未连接」。保持现状，前端下一轮
	-- api/status 会拿到真实状态；真要重建请用 restart 或先断开。
	if action == "start" then
		local st = read_state() or {}
		local up = st.connected and pid_alive(st.core_pid)
		local pending = fs.readfile("/var/run/ace.pending") or ""
		-- pending=up 不等于「真的有人在连」：stop 或并发 restart 中途失败会留下
		-- 残留标记，此时若照旧 noop，用户点「连接」永远没反应（2026-12-26 19:00
		-- 真机事故）。必须 ubus 里真的有 ace 实例才算正在连接。
		local p_up = pending:match("^%s*up") ~= nil
		local attached = p_up and (
			(sys.exec("ubus call service list '{\"name\":\"ace\"}' 2>/dev/null") or ""):find('"ace"', 1, true) ~= nil
		)
		if up or attached then
			http.prepare_content("application/json")
			http.write_json({ ok = true, action = action, noop = true })
			return
		end
		if p_up then
			fs.remove("/var/run/ace.pending")
		end
	end

	-- 连接/断开都是秒级动作，同步跑完再回话，前端不用猜
	sys.call("/etc/init.d/ace " .. action .. " >/dev/null 2>&1")
	http.prepare_content("application/json")
	http.write_json({ ok = true, action = action })
end

function api_log()
	-- 读接口顺手做日志限额：超限就保留尾部并截断，防止 tmpfs 被写满
	for _, f in ipairs({ "/var/log/ace.log", "/var/log/ace-watchdog.log", "/etc/ace/ace.log" }) do
		local st = fs.stat(f)
		if st and (st.size or 0) > LOG_MAX then
			sys.call("{ tail -c 262144 '" .. f .. "' > '" .. f .. ".t' && mv '" .. f .. ".t' '" .. f .. "'; } 2>/dev/null")
		end
	end

	-- 日志分两个来源，都要给；顺序上引擎在前、服务事件在后 —— 面板会自动滚到底部，
	-- 带日期的服务事件（隧道就绪 / 加 zone / 看门狗）落在可视区里更有用。
	--   服务事件：init.d 里 logger -t ace 写的，只在 logread
	--   引擎输出：run.sh 把引擎 stdout 重定向到 /var/log/ace.log；引擎自身另有 /etc/ace/ace.log
	-- 之前只读 /var/log/ace.log —— 引擎在守护模式下几乎不写 stdout，面板长期显示「暂无日志」。
	local parts = {}
	local eng = sys.exec("tail -n 200 /var/log/ace.log 2>/dev/null")
	if not eng or eng:gsub("%s", "") == "" then
		eng = sys.exec("tail -n 200 /etc/ace/ace.log 2>/dev/null")
	end
	if eng and eng:gsub("%s", "") ~= "" then
		parts[#parts + 1] = "── 引擎 ──\n" .. eng
	end
	-- -t 给每行加 [epoch.xxx]，据此按清除水位过滤旧服务事件。
	-- logread 没有定点删除接口，这是唯一能"清掉"环形缓冲里 ace: 条目的办法。
	local watermark = 0
	local wf = io.open("/tmp/ace-log-clear-ts", "r")
	if wf then
		watermark = tonumber(wf:read("*l")) or 0
		wf:close()
	end
	local svc_raw = sys.exec("logread -t -e 'ace:' 2>/dev/null | tail -n 200")
	local svc_lines = {}
	if svc_raw then
		for line in svc_raw:gmatch("[^\n]+") do
			local ts = line:match("%[(%d+)%.%d+%]")
			if not ts or (tonumber(ts) or 0) >= watermark then
				-- 去掉 -t 加的 [epoch.xxx]，并简化 logger 前缀（与原 sed 输出一致）
				line = line:gsub("%[%d+%.%d+%]%s*", "")
				line = line:gsub(" user%.%w+ ace: ", " ")
				svc_lines[#svc_lines + 1] = line
			end
		end
	end
	local svc = table.concat(svc_lines, "\n")
	if svc:gsub("%s", "") ~= "" then
		parts[#parts + 1] = "── 服务事件 ──\n" .. svc
	end

	local body = table.concat(parts, "\n")
	http.prepare_content("text/plain; charset=utf-8")
	http.write(body ~= "" and body or "（暂无日志）\n")
end

-- ---------------------------------------------------------------- 设置读写
-- 不走 luci.cbi：ImmortalWrt 24.10 的 luci-compat CBI 桥在渲染时拿不到
-- L.ctx.authsession，has_uci_access 恒为 false，整页只剩「权限不足，无法读取
-- UCI 配置。」。这里由服务端（uhttpd 以 root 运行）直接读写 uci，绕开这层。
local SETTING_KEYS = {
	tun = "flag", proto = "proto", openvpn = "flag", openvpn_region = "region",
	country = "region",
	ipv6 = "flag", dns_takeover = "flag", dns_leak = "flag",
	lan_watchdog = "flag", watchdog_action = "waction", mixed_port = "port",
	api_port = "port", core = "core", enabled = "flag",
}

-- core 必须是白名单目录下、真实存在且有可执行位的文件。仅校验「以 / 开头」
-- 的话，叠加 CSRF 就能以 root 执行任意二进制。
local function core_ok(path)
	if not path or path == "" or path:sub(1, 1) ~= "/" then
		return false
	end
	for _, p in ipairs({ "/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/", "/etc/ace/core/" }) do
		if path:sub(1, #p) == p then
			return is_exe(path) ~= nil
		end
	end
	return false
end

function api_settings()
	local c = cursor()
	local out = {}
	for k in pairs(SETTING_KEYS) do
		out[k] = c:get("ace", "main", k) or ""
	end
	out.enabled = fs.access("/etc/rc.d/S99ace") and "1" or "0"
	out.vpn_countries = vpn_country_stats()
	http.prepare_content("application/json")
	http.write_json(out)
end

function api_save()
	if not csrf_ok() then
		return csrf_deny()
	end

	local c = cursor()

	-- 先全量校验、再落盘：部分提交后返回 400 会让 uci 与运行状态不一致
	local pending_vals, errs = {}, {}
	for k, kind in pairs(SETTING_KEYS) do
		local v = http.formvalue(k)
		if v ~= nil then
			v = v:gsub("^%s+", ""):gsub("%s+$", "")
			local ok = true
			if kind == "flag" then
				v = (v == "1" or v == "true" or v == "on") and "1" or "0"
			elseif kind == "proto" then
				ok = ({ awg = true, wg = true, wwarp = true, masque = true, ["masque-h2"] = true, ["masque-mm"] = true })[v] == true
			elseif kind == "port" then
				local n = tonumber(v)
				ok = n ~= nil and n >= 1 and n <= 65535
			elseif kind == "region" then
				v = v:upper()
				ok = (v == "") or (v:match("^[A-Z][A-Z]$") ~= nil)
			elseif kind == "waction" then
				ok = (v == "reboot" or v == "none")
			elseif kind == "core" then
				-- 空 = 用 run.sh 的默认 /usr/bin/mihomo（界面上写的就是「留空则用」）
				ok = (v == "") or core_ok(v)
			end
			if not ok then
				errs[#errs + 1] = k
			elseif k ~= "enabled" then
				pending_vals[k] = v
			end
		end
	end

	if #errs > 0 then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, invalid = errs })
		return
	end

	-- OpenVPN 出口是「基础协议之上再挂一层 mihomo openvpn 出站」，链式协议
	-- （wwarp / masque-mm）本身已经是两层，再叠一层引擎会直接拒绝。这里提前
	-- 拦下并说清原因，比「保存成功、连接时失败」好。
	local ovpn = pending_vals.openvpn or c:get("ace", "main", "openvpn")
	local proto = pending_vals.proto or c:get("ace", "main", "proto")
	if ovpn == "1" and (proto == "wwarp" or proto == "masque-mm") then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "openvpn_chain", invalid = { "openvpn" } })
		return
	end

	for k, v in pairs(pending_vals) do
		c:set("ace", "main", k, v)
	end
	c:commit("ace")

	-- 开机自启是 rc.d 里的符号链接，不归 uci 管
	local want = http.formvalue("enabled")
	if want ~= nil then
		local on = (want == "1" or want == "true" or want == "on")
		local is_on = fs.access("/etc/rc.d/S99ace") ~= nil
		if on ~= is_on then
			sys.call("/etc/init.d/ace " .. (on and "enable" or "disable") .. " >/dev/null 2>&1")
		end
	end

	-- 重启放后台：隧道重建要十几秒，同步等会把 HTTP 请求挂住。
	-- restart=0 时只落盘不重启（首页协议快切在服务未运行时用：引擎没在跑，
	-- restart 会把一个故意停掉的服务拉起来）。
	--
	-- 合并窗口：连续改两项设置（如先切协议再选地区）各起一个 sleep 1 的
	-- restart，两个 stop/start 会交错——一个 start 的 connect 刚起就被另一个
	-- restart 的 stop 杀掉，最后停在 inactive 还留着 pending=up（2026-12-26
	-- 19:00 真机事故）。改成单个 worker：保存只打 need 标记，worker 走完一轮
	-- 再看标记决定要不要补一轮；每轮 restart 读到的都是最新 uci。
	if http.formvalue("restart") ~= "0" then
		sys.call([[need=/var/run/ace-restart.need; pidf=/var/run/ace-restart.pid; touch "$need"
if ! kill -0 "$(cat "$pidf" 2>/dev/null)" 2>/dev/null; then
	( while [ -f "$need" ]; do
		rm -f "$need"; sleep 1
		/etc/init.d/ace restart >/dev/null 2>&1
	done
	rm -f "$pidf" ) >/dev/null 2>&1 &
	echo $! > "$pidf"
fi]])
	end
	http.prepare_content("application/json")
	http.write_json({ ok = true, saved = pending_vals })
end

-- ---------------------------------------------------------------- 内核下载
-- 引擎自带 mihomo 下载：官方源 + 镜像，每个候选都过内嵌 SHA256（v1.19.32），
-- 校验不过直接拒绝，所以这里不需要再拼一套下载脚本。
-- 下载约 15 MB，放后台跑，界面轮询 api_status 的 core_installing。
function api_core()
	if not csrf_ok() then
		return csrf_deny()
	end

	if (http.formvalue("action") or "") ~= "install" then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "unknown action" })
		return
	end

	if fs.access(CORE_FLAG) then
		http.prepare_content("application/json")
		http.write_json({ ok = true, installing = true })
		return
	end

	-- 下载成功后让新内核真正生效：Linux 下替换正在执行的二进制，旧进程仍
	-- 持有旧 inode。只换文件不重启的话，界面读磁盘显示新版本，流量却还走旧内核，
	-- 看起来就是「下载了没更新」。所以下载命令返回 0 时接着重启服务（同一条
	-- 链路：stop 幂等清理 → 两阶段接管重建隧道）。
	-- 只在服务本就在跑时重启：用户故意停着服务时下载内核，不该把服务拉起来。
	local st = read_state() or {}
	local was_running = st.connected and pid_alive(st.core_pid)
	local restart = was_running
		and (" && /etc/init.d/ace restart >>" .. CORE_LOG .. " 2>&1")
		or ""

	-- 标记先落盘再起进程，否则界面第一次轮询会看不到进度
	fs.writefile(CORE_FLAG, "1\n")
	sys.call(": > " .. CORE_LOG .. "; ( WARP_CLIENT_HOME=/etc/ace /usr/bin/ace-engine core -dir " ..
		CORE_DIR .. " -force >>" .. CORE_LOG .. " 2>&1" .. restart ..
		"; rm -f " .. CORE_FLAG .. " ) >/dev/null 2>&1 &")

	http.prepare_content("application/json")
	http.write_json({ ok = true, installing = true })
end

-- ---------------------------------------------------------------- 分流数据
-- geosite.dat / geoip.metadb 各约 6-11 MB，官方源 + 镜像，后台下载，界面轮询
-- api_status 的 geo_installing。-force = 手动更新：删旧文件重下最新版。
-- 下载成功且服务在跑时重启，让新数据真正生效——规则是连接时渲染进
-- config.yaml 的，光换文件不重启不会生效。
function api_geo()
	if not csrf_ok() then
		return csrf_deny()
	end

	if (http.formvalue("action") or "") ~= "update" then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "unknown action" })
		return
	end

	if fs.access(GEO_FLAG) then
		http.prepare_content("application/json")
		http.write_json({ ok = true, installing = true })
		return
	end

	local st = read_state() or {}
	local was_running = st.connected and pid_alive(st.core_pid)
	local restart = was_running
		and (" && /etc/init.d/ace restart >>" .. GEO_LOG .. " 2>&1")
		or ""

	fs.writefile(GEO_FLAG, "1\n")
	sys.call(": > " .. GEO_LOG .. "; ( WARP_CLIENT_HOME=/etc/ace /usr/bin/ace-engine geo -dir " ..
		CORE_DIR .. " -force >>" .. GEO_LOG .. " 2>&1" .. restart ..
		"; rm -f " .. GEO_FLAG .. " ) >/dev/null 2>&1 &")

	http.prepare_content("application/json")
	http.write_json({ ok = true, installing = true })
end

-- ---------------------------------------------------------------- VPN Gate 节点
-- 引擎的 vpn-refresh 只重写 /etc/ace/vpngate-nodes-v2.json（节点列表），不碰
-- 连接/路由/DNS，所以刷新可以和服务并行、不中断隧道。抓 95 个节点约 5 秒。
-- 1MB 的缓存不适合每次轮询解析：引擎把结果压成一行 JSON 落到 VPN_STAT，
-- 界面只读这个几百字节的小文件。缓存本身的时间用 stat 拿（不用解析内容）。
function api_vpn()
	local action = http.formvalue("action") or "status"

	if action == "refresh" then
		if not csrf_ok() then
			return csrf_deny()
		end
		if fs.access(VPN_FLAG) then
			http.prepare_content("application/json")
			http.write_json({ ok = true, refreshing = true })
			return
		end
		-- stdout = 一行结果 JSON（ok/count/countries/at），stderr = 阶段日志
		fs.writefile(VPN_FLAG, "1\n")
		sys.call(": > " .. VPN_LOG .. "; ( WARP_CLIENT_HOME=/etc/ace /usr/bin/ace-engine vpn-refresh >" ..
			VPN_STAT .. " 2>>" .. VPN_LOG .. "; rm -f " .. VPN_FLAG .. " ) >/dev/null 2>&1 &")
		http.prepare_content("application/json")
		http.write_json({ ok = true, refreshing = true })
		return
	end

	-- status（只读）：刷新中看 flag；完成后看结果 JSON；缓存时间看 stat。
	local refreshing = fs.access(VPN_FLAG) and true or false
	local result = nil
	local cached = fs.readfile(VPN_STAT)
	if cached and cached:gsub("%s", "") ~= "" then
		local ok, data = pcall(function() return require("luci.jsonc").parse(cached) end)
		if ok and type(data) == "table" then result = data end
	end
	local st = fs.stat(VPN_CACHE)
	local logtail = (sys.exec("tail -n 3 " .. VPN_LOG .. " 2>/dev/null") or ""):gsub("%s+$", "")
	http.prepare_content("application/json")
	http.write_json({
		ok = true,
		refreshing = refreshing,
		result = result,                       -- {ok,count,countries,at} 或 null
		cache_mtime = st and tonumber(st.mtime) or nil,
		cache_exists = st and true or false,
		log = logtail,
	})
end
-- ---------------------------------------------------------------- LED 氛围灯
-- 首页顶栏的开关：status 只读(GET)，on/off 写(POST + CSRF)。
-- 只控制 /etc/init.d/ace-led-breath（纯灯光服务），不碰网络/TUN/隧道。
local LED_INIT = "/etc/init.d/ace-led-breath"

function api_led()
	local action = http.formvalue("action") or "status"

	if action == "status" then
		local on = fs.access("/var/run/ace-led-breath.pid") and true or false
		http.prepare_content("application/json")
		http.write_json({ ok = true, on = on })
		return
	end

	if not csrf_ok() then
		return csrf_deny()
	end

	if action ~= "on" and action ~= "off" then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "unknown action" })
		return
	end

	if action == "on" then
		sys.call(LED_INIT .. " enable >/dev/null 2>&1; " .. LED_INIT .. " start >/dev/null 2>&1")
	else
		sys.call(LED_INIT .. " stop >/dev/null 2>&1; " .. LED_INIT .. " disable >/dev/null 2>&1")
	end
	http.prepare_content("application/json")
	http.write_json({ ok = true, on = (action == "on") })
end

-- 链路地球的实时访问数据：只读 /tmp/ace-atlas/feed.json（采集器每秒写一次，
-- 全是内存盘，不碰闪存）。采集器没跑时返回空数组，页面静默退化成静态链路。
-- 城市归属在客户端查；这里只透传域名、目标 IP、字节数与发生时间。
local ATLAS_FEED = "/tmp/ace-atlas/feed.json"
function api_atlas()
	http.prepare_content("application/json")
	local raw = fs.readfile(ATLAS_FEED)
	if not raw or raw == "" then
		http.write_json({ ts = os.time(), events = {}, active = {}, running = false })
		return
	end
	local ok, data = pcall(function() return require("luci.jsonc").parse(raw) end)
	if not ok or type(data) ~= "table" then
		http.write_json({ ts = os.time(), events = {}, active = {}, running = false })
		return
	end
	data.running = true
	http.write_json(data)
end

-- ---------------------------------------------------------------- 地球详情页
-- 点亮国家 / 今日出国 / 未点亮 / 南北极打卡 / 全球旅行家徽章。
--
-- 数据真源是 lifetime.tsv（唯一碰闪盘的 atlas 组件，采集器每 5 分钟 flush）。
-- detail 只读它做内存聚合，不再起进程；前端拿到的就是「已点亮集合 + 每国累计
-- + 24h 热力 + 徽章达成」，不重复碰文件。
--
-- 分母 = 前端 atlas_detail.htm 的 CC 表可点亮国家数（当前 249 = ISO 250 国家码 − aq 南极）。
-- aq 走极地打卡不进分母；已点亮计数排除 xx（未识别），否则「未识别」占一个名额。
-- ⚠ DENOM 与最高徽章 need 必须和前端 CC 表国家数（tools/make_atlas_detail.py 的 CC，去 aq）同步：
-- 改国家表要同步改这两处，否则「全亮」时进度差一截、全球旅行家徽章永远差 1 国拿不到
-- （lit 顶天 = CC 表可点亮国家数）。
-- 徽章档位 5 / 15 / 40 / 249（全亮）：入门 / 小有名气 / 半个地球 / 全球旅行家。
local ATLAS_LIFETIME = "/etc/ace/atlas/lifetime.tsv"
local ATLAS_LIFETIME_BIN = "/usr/bin/ace-atlas-lifetime.sh"
local ATLAS_DENOM = 249
local ATLAS_BADGES = {
	{ need = 5,   key = "starter",  name = "初来乍到" },
	{ need = 15,  key = "voyager",  name = "小有名气" },
	{ need = 40,  key = "half",     name = "半个地球" },
	{ need = 249, key = "globetrotter", name = "全球旅行家" },
}

-- 全球旅客认证（持久化在 sqlite）：打开过彩蛋礼物即获「ACE 认证全球旅客」。
-- 库文件 /etc/ace/atlas/gt.db 与 lifetime.tsv 同目录；包内不含 /etc/ace，
-- opkg 升级/重装都不覆盖，固件 sysupgrade 由 /lib/upgrade/keep.d/ace 保留。
-- 单行表 id=1：cert_at 首次认证时间永不改写；每次认证只刷新点亮/极地快照。
-- 库丢了不致命——再开一次彩蛋卡即可重新写入（前端在 atdEggOpen 调 POST）。
local ATLAS_GT_DB = "/etc/ace/atlas/gt.db"
local ATLAS_FOOTPRINTS = "/usr/share/ace/atlas/footprints.tsv"
local function atlas_gt_sql(sql)
	return sys.exec("sqlite3 -cmd '.timeout 3000' '" .. ATLAS_GT_DB .. "' \"" .. sql .. "\" 2>/dev/null") or ""
end
local function atlas_q(s)
	return (tostring(s or ""):gsub("'", "''"))
end
local function atlas_gt_scalar(sql)
	return (atlas_gt_sql(sql):match("[^\r\n]+") or "")
end
local function atlas_gt_init()
	sys.call("mkdir -p /etc/ace/atlas")
	atlas_gt_sql("CREATE TABLE IF NOT EXISTS gt_cert (id INTEGER PRIMARY KEY CHECK (id = 1), cert_at INTEGER NOT NULL, lit INTEGER NOT NULL DEFAULT 0, denom INTEGER NOT NULL DEFAULT 249, polar_south INTEGER NOT NULL DEFAULT 0, polar_north INTEGER NOT NULL DEFAULT 0, no TEXT NOT NULL DEFAULT '0249')")
	-- Polaris 会签认证：与 ACE 认证同库、同生命周期，升级保留
	atlas_gt_sql("CREATE TABLE IF NOT EXISTS polaris_cert (id INTEGER PRIMARY KEY CHECK (id = 1), cert_at INTEGER NOT NULL, scr INTEGER NOT NULL DEFAULT 0, no TEXT NOT NULL DEFAULT '0001')")
	-- 旧库平滑升级：只补列，不动 cert_at / scr / no
	local cols = atlas_gt_sql("PRAGMA table_info(polaris_cert)")
	if not cols:find("|egg|", 1, true) then atlas_gt_sql("ALTER TABLE polaris_cert ADD COLUMN egg INTEGER NOT NULL DEFAULT 0") end
	if not cols:find("|quiz|", 1, true) then atlas_gt_sql("ALTER TABLE polaris_cert ADD COLUMN quiz INTEGER NOT NULL DEFAULT 0") end
	if not cols:find("|endorse|", 1, true) then atlas_gt_sql("ALTER TABLE polaris_cert ADD COLUMN endorse INTEGER NOT NULL DEFAULT 0") end
	-- 探索去重账（cc+栏位只记一次）与服务端出题账
	atlas_gt_sql("CREATE TABLE IF NOT EXISTS polaris_explore (cc TEXT NOT NULL, col INTEGER NOT NULL, day TEXT NOT NULL, ts INTEGER NOT NULL, PRIMARY KEY (cc, col))")
	atlas_gt_sql("CREATE TABLE IF NOT EXISTS polaris_quiz (qid INTEGER PRIMARY KEY AUTOINCREMENT, cc TEXT NOT NULL, col INTEGER NOT NULL, ai INTEGER NOT NULL, o0 TEXT NOT NULL, o1 TEXT NOT NULL, o2 TEXT NOT NULL, o3 TEXT NOT NULL, passed INTEGER NOT NULL DEFAULT 0, ts INTEGER NOT NULL)")
end
local function atlas_polaris_tier(stars)
	if stars >= 249 then return 4, "双向会签" end
	if stars >= 100 then return 3, "深空共航" end
	if stars >= 25 then return 2, "星图领航" end
	return 1, "初见星辉"
end
local function atlas_polaris_read()
	local raw = atlas_gt_sql("SELECT cert_at, scr, no, egg, quiz, endorse FROM polaris_cert WHERE id = 1")
	raw = raw:gsub("[\r\n]+$", "")
	local at, scr, no, egg, quiz, endorse = raw:match("^(%d+)|(%d+)|([^|]+)|(%d+)|(%d+)|(%d+)$")
	if not at then
		return { cert = false }
	end
	local explore = tonumber(atlas_gt_scalar("SELECT COUNT(*) FROM polaris_explore")) or 0
	local stars = (tonumber(scr) or 0) + math.floor(explore / 8) + (tonumber(egg) or 0) * 3 + (tonumber(quiz) or 0) * 5
	local tier, name = atlas_polaris_tier(stars)
	local need = 0
	if tier == 1 then need = 25 - stars
	elseif tier == 2 then need = 100 - stars
	elseif tier == 3 then need = 249 - stars end
	return {
		cert = true, at = tonumber(at), scr = tonumber(scr) or 0, no = no or "0001",
		egg = (tonumber(egg) or 0), quiz = (tonumber(quiz) or 0), endorse = tonumber(endorse) or 0,
		explore = explore, stars = stars, tier = tier, tier_name = name,
		need = need, endorse_open = stars >= 249
	}
end
local function atlas_gt_read()
	local raw = atlas_gt_sql("SELECT cert_at, lit, denom, polar_south, polar_north, no FROM gt_cert WHERE id = 1")
	raw = raw:gsub("[\r\n]+$", "")
	local at, lit, denom, south, north, no = raw:match("^(%d+)|(%d+)|(%d+)|(%d+)|(%d+)|([^|]+)$")
	if not at then
		return { cert = false }
	end
	return {
		cert = true,
		at = tonumber(at),
		lit = tonumber(lit) or 0,
		denom = tonumber(denom) or ATLAS_DENOM,
		south = tonumber(south) or 0,
		north = tonumber(north) or 0,
		no = no or "0249",
	}
end

-- 解析 lifetime.tsv 成 { countries = {cc -> {first=, total=}}, polar = {south=,north=} }。
-- 容错：文件缺失/行格式不符直接跳过，绝不因一行脏数据让整个详情页 500。
local function atlas_parse_lifetime()
	local st = { countries = {}, polar = {}, today_hours = {}, yday_hours = {}, ydate = "" }
	local raw = fs.readfile(ATLAS_LIFETIME)
	if not raw then
		return st, false
	end
	local today = os.date("%Y-%m-%d")
	-- lifetime.tsv 用 tab 分隔（lifetime.sh 的 awk OFS='\t'）。按 tab 切行，
	-- day 行的国家格子从第 4 列开始（day <date> <hour> <cc:cnt> ...）。
	-- 逐行容错：列数不足/格式不符直接跳过，一行脏数据不拖垮整个详情页。
	for line in raw:gmatch("[^\n]+") do
		if line:sub(1, 1) == "#" then
			-- 注释行（# v1）
		else
			local fields = {}
			for tok in line:gmatch("[^\t]+") do
				fields[#fields + 1] = tok
			end
			local kind = fields[1]
			if kind == "country" then
				-- 国家码统一大写：lifetime 旧数据/采集器历史可能混有小写 cc，
				-- 不归一会把 cn 和 CN 当成两个国家（lit 虚高超过分母）。
				local cc, first = fields[2] and fields[2]:upper() or nil, fields[3]
				local total = tonumber(fields[4]) or 0
				-- XX（未识别）不是国家，不进点亮集合，否则「未识别」占一个名额
				if cc and cc ~= "XX" and total > 0 then
					local e = st.countries[cc]
					if e then
						e.total = e.total + total
						if first and (not e.first or first < e.first) then e.first = first end
					else
						st.countries[cc] = { first = first, total = total }
					end
				end
			elseif kind == "polar" then
				local pole, date = fields[2], fields[3]
				if pole == "south" or pole == "north" then
					st.polar[pole] = date
				end
			elseif kind == "day" then
				local d, hr = fields[2], tonumber(fields[3])
				if d and hr then
					-- 今日 vs 昨日（day.tsv 最多 2 个日期，非今日的按最近一个算昨日）
					local target
					if d == today then
						target = st.today_hours
					else
						if not st.ydate or st.ydate < d then st.ydate = d end
						target = st.yday_hours
					end
					target[hr] = target[hr] or {}
					for i = 4, #fields do
						local c, n = fields[i]:match("^(%S+):(%d+)$")
						if c then c = c:upper() end
						if c and c ~= "XX" and tonumber(n) then
							target[hr][c] = (target[hr][c] or 0) + tonumber(n)
						end
					end
				end
			end
		end
	end
	return st, true
end

function api_atlas_detail()
	local st, has = atlas_parse_lifetime()

	-- 已点亮国家列表（按累计降序，前端铺地球 + 排名用）
	local lit, lit_list, today_cnt = 0, {}, 0
	for cc, e in pairs(st.countries) do
		lit = lit + 1
		lit_list[#lit_list + 1] = { cc = cc, first = e.first, total = e.total }
	end
	table.sort(lit_list, function(a, b) return a.total > b.total end)

	-- 今日累计（各国家今日格子之和）——「今日出国 N 国」= 今日格子出现过几次国家
	local today_cc = {}
	for _, cells in pairs(st.today_hours) do
		for c in pairs(cells) do today_cc[c] = true end
	end
	for c in pairs(today_cc) do today_cnt = today_cnt + 1 end

	-- 徽章达成
	local badges = {}
	for _, b in ipairs(ATLAS_BADGES) do
		badges[#badges + 1] = {
			key = b.key, name = b.name, need = b.need,
			got = (lit >= b.need) and true or false,
		}
	end

	local pct = 0
	if lit > 0 then
		pct = math.floor(lit * 10000 / ATLAS_DENOM + 0.5) / 100
	end

	-- 24h 热力压成数组（前端直接铺 24 格），每格 = 今日该小时点亮的国家数
	local heat_today, heat_yday = {}, {}
	local max_t, max_y = 0, 0
	for h = 0, 23 do
		local cells, n = st.today_hours[h], 0
		if cells then for _ in pairs(cells) do n = n + 1 end end
		heat_today[h + 1] = n
		if n > max_t then max_t = n end
		local yc, yn = st.yday_hours[h], 0
		if yc then for _ in pairs(yc) do yn = yn + 1 end end
		heat_yday[h + 1] = yn
		if yn > max_y then max_y = yn end
	end

	http.prepare_content("application/json")
	http.write_json({
		ok = true,
		has = has,
		denom = ATLAS_DENOM,
		lit = lit,
		pct = pct,
		countries = lit_list,
		today_cc = today_cnt,
		polar = {
			-- bool 供前端点亮判定，date 单独给（打卡那天）
			south = (st.polar.south ~= nil) and true or false,
			north = (st.polar.north ~= nil) and true or false,
			south_date = st.polar.south or "",
			north_date = st.polar.north or "",
		},
		badges = badges,
		heat_today = heat_today,
		heat_yday = heat_yday,
		heat_max = math.max(max_t, max_y, 1),
		-- 全球旅客认证（首页右上角徽章显示依据）；未认证时只有 { cert = false }
		gt = atlas_gt_read(),
		polaris = atlas_polaris_read(),
		at = os.time(),
	})
end

-- 极地打卡（写）：POST + CSRF。只接受 pole=south|north，其余一律拒绝。
-- 调 lifetime.sh stamp，脚本内部有 mkdir 锁 + 原子写，并发安全。
function api_atlas_stamp()
	if not csrf_ok() then
		return csrf_deny()
	end
	local pole = http.formvalue("pole") or ""
	if pole ~= "south" and pole ~= "north" then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "pole must be south|north" })
		return
	end
	-- 白名单已挡注入，sys.call 同步跑（脚本 mkdir 锁 + 原子写，快）
	sys.call(ATLAS_LIFETIME_BIN .. " stamp " .. pole .. " >/dev/null 2>&1")
	-- 不信脚本返回码：重读 lifetime 验证极地确实被点亮，把真实效果返给前端。
	-- （sys.call 返回码在不同 LuCI 版本语义不稳，验证比信任更可靠。）
	local st = atlas_parse_lifetime()
	local lit = (st.polar[pole] ~= nil)
	http.prepare_content("application/json")
	http.write_json({ ok = lit and true or false, pole = pole, date = st.polar[pole] or "" })
end

-- 地球攻略：白名单读 /usr/share/ace/atlas/quests.tsv（与详情页同源）。
-- 三次确认只是前端的劝阻仪式，不是安全边界；安全边界在这里——cc 必须在白名单里，
-- 任意伪造请求也只能点亮清单内这 32 国（全量 249 的大头仍要靠真实流量）。
local ATLAS_QUEST_FILE = "/usr/share/ace/atlas/quests.tsv"
local function atlas_quest_whitelist()
	local set = {}
	local f = io.open(ATLAS_QUEST_FILE, "r")
	if not f then
		return set
	end
	for line in f:lines() do
		local cc = line:match("^([A-Z][A-Z])\t")
		if cc then
			set[cc] = true
		end
	end
	f:close()
	return set
end

-- GET：只读返回白名单国家码（调试/核对用）；POST + CSRF：直点一个国家（写 lifetime）。
-- 已点亮的国家不重复写（保留真实首亮日期与累计次数）；脚本返回码不可信，重读验证。
function api_atlas_quest()
	if http.getenv("REQUEST_METHOD") ~= "POST" then
		local set = atlas_quest_whitelist()
		local list = {}
		for cc in pairs(set) do
			list[#list + 1] = cc
		end
		table.sort(list)
		http.prepare_content("application/json")
		http.write_json({ ok = true, quests = list })
		return
	end
	if not csrf_ok() then
		return csrf_deny()
	end
	local cc = string.upper((http.formvalue("cc") or ""):match("^%s*(.-)%s*$") or "")
	local set = atlas_quest_whitelist()
	if not set[cc] then
		http.status(400, "Bad Request")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "not_in_quest_list" })
		return
	end
	local before = atlas_parse_lifetime()
	local already = before.countries[cc] ~= nil
	if not already then
		sys.call(ATLAS_LIFETIME_BIN .. " stampc " .. cc .. " >/dev/null 2>&1")
	end
	local st = atlas_parse_lifetime()
	local lit = st.countries[cc] ~= nil
	http.prepare_content("application/json")
	http.write_json({
		ok = lit and true or false,
		cc = cc,
		already = already,
		date = (lit and st.countries[cc] and st.countries[cc].first) or "",
	})
end

-- 全球旅客认证：GET 只读查询；POST + CSRF 写入认证（幂等，首次 cert_at 不变）。
-- 门槛：当下已全亮（lit >= ATLAS_DENOM）才允许认证——没全亮的人看不到彩蛋，
-- 就算有人手工构造请求也不给认证。
function api_atlas_gt()
	if http.getenv("REQUEST_METHOD") ~= "POST" then
		http.prepare_content("application/json")
		http.write_json({ ok = true, gt = atlas_gt_read() })
		return
	end
	if not csrf_ok() then
		return csrf_deny()
	end
	local st = atlas_parse_lifetime()
	local lit = 0
	for _ in pairs(st.countries) do lit = lit + 1 end
	if lit < ATLAS_DENOM then
		http.status(403, "Forbidden")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "not_certified", lit = lit, denom = ATLAS_DENOM })
		return
	end
	local south = st.polar.south and 1 or 0
	local north = st.polar.north and 1 or 0
	local now = os.time()
	atlas_gt_init()
	-- INSERT OR IGNORE 保留首次 cert_at / no；UPDATE 只刷新快照字段。
	atlas_gt_sql("INSERT OR IGNORE INTO gt_cert (id, cert_at, lit, denom, polar_south, polar_north, no) VALUES (1, " .. now .. ", " .. lit .. ", " .. ATLAS_DENOM .. ", " .. south .. ", " .. north .. ", '0249')")
	atlas_gt_sql("UPDATE gt_cert SET lit = " .. lit .. ", denom = " .. ATLAS_DENOM .. ", polar_south = " .. south .. ", polar_north = " .. north .. " WHERE id = 1")
	local gt = atlas_gt_read()
	http.prepare_content("application/json")
	http.write_json({ ok = gt.cert and true or false, gt = gt })
end

-- Polaris 领航问答：从真实足迹 8 栏动态出 3 道四选一，服务端保存正确项下标，
-- 前端只能回传选项下标，杜绝自造题库 / 前端改答案。
local ATLAS_FP_COLS = { "吃", "喝", "玩", "历史", "文化", "艺术", "景点", "冷知识" }
local function atlas_polaris_make_quiz(lit)
	local raw = fs.readfile(ATLAS_FOOTPRINTS)
	if not raw then return nil end
	local rows, pool = {}, {}
	for line in raw:gmatch("[^\r\n]+") do
		local f = {}
		for tok in line:gmatch("[^\t]+") do f[#f + 1] = tok end
		if #f >= 9 then
			local cc = f[1]:upper()
			rows[cc] = { f[2], f[3], f[4], f[5], f[6], f[7], f[8], f[9] }
			if lit[cc] then pool[#pool + 1] = cc end
		end
	end
	if #pool < 4 then return nil end
	local qid = tonumber(atlas_gt_scalar("SELECT COALESCE(MAX(qid), 0) + 1 FROM polaris_quiz")) or 1
	local now = os.time()
	local out = {}
	for k = 1, 3 do
		local cc = pool[math.random(#pool)]
		local col = math.random(0, 7)
		local ans = rows[cc][col + 1]
		local opts = { ans }
		local guard = 0
		while #opts < 4 and guard < 80 do
			guard = guard + 1
			local oc = pool[math.random(#pool)]
			if oc ~= cc then
				local v = rows[oc][col + 1]
				local dup = false
				for j = 1, #opts do if opts[j] == v then dup = true end end
				if not dup then opts[#opts + 1] = v end
			end
		end
		if #opts < 4 then return nil end
		for j = #opts, 2, -1 do
			local r = math.random(j)
			opts[j], opts[r] = opts[r], opts[j]
		end
		local ai = 0
		for j = 1, 4 do if opts[j] == ans then ai = j - 1 end end
		atlas_gt_sql("INSERT INTO polaris_quiz (qid, cc, col, ai, o0, o1, o2, o3, passed, ts) VALUES (" ..
			qid .. ", '" .. atlas_q(cc) .. "', " .. col .. ", " .. ai .. ", '" ..
			atlas_q(opts[1]) .. "', '" .. atlas_q(opts[2]) .. "', '" .. atlas_q(opts[3]) .. "', '" ..
			atlas_q(opts[4]) .. "', 0, " .. now .. ")")
		out[#out + 1] = { qid = qid, cc = cc, col = col, col_name = ATLAS_FP_COLS[col + 1], options = opts }
		qid = qid + 1
	end
	return out
end

-- Polaris 会签认证：GET 只读；POST + CSRF，且必须先持有 ACE 认证（防未全亮者伪造）。
-- act=scr 刮开足迹 / explore 点开维基 / egg 彩蛋 / quiz_get|quiz_post 领航问答 / endorse 玩家反签。
-- 所有星等落 SQLite，只增不减，首次 cert_at 不变，升级保留。
function api_atlas_polaris()
	if http.getenv("REQUEST_METHOD") ~= "POST" then
		http.prepare_content("application/json")
		http.write_json({ ok = true, polaris = atlas_polaris_read() })
		return
	end
	if not csrf_ok() then
		return csrf_deny()
	end
	local gt = atlas_gt_read()
	if not gt.cert then
		http.status(403, "Forbidden")
		http.prepare_content("application/json")
		http.write_json({ ok = false, error = "ace_not_certified" })
		return
	end
	local st = atlas_parse_lifetime()
	local lit = st.countries
	local lit_n = 0
	for _ in pairs(lit) do lit_n = lit_n + 1 end
	local now = os.time()
	local act = http.formvalue("act") or "scr"
	local ok, extra = true, nil
	atlas_gt_init()
	atlas_gt_sql("INSERT OR IGNORE INTO polaris_cert (id, cert_at, scr, no) VALUES (1, " .. now .. ", 0, '0001')")

	if act == "scr" then
		local cc = (http.formvalue("cc") or ""):upper()
		if cc ~= "" and not lit[cc] then
			ok, extra = false, "cc_not_lit"
		else
			local scr = tonumber(http.formvalue("scr")) or 0
			if scr < 0 then scr = 0 end
			if scr > math.min(ATLAS_DENOM, lit_n) then scr = math.min(ATLAS_DENOM, lit_n) end
			scr = math.floor(scr)
			atlas_gt_sql("UPDATE polaris_cert SET scr = MAX(scr, " .. scr .. ") WHERE id = 1")
		end
	elseif act == "explore" then
		local cc = (http.formvalue("cc") or ""):upper()
		local col = tonumber(http.formvalue("col")) or -1
		if col < 0 or col > 7 or not lit[cc] then
			-- CC / 栏位不在已点亮集合内，直接拒绝
			ok, extra = false, "bad_explore"
		end
		if ok then
			local today = os.date("%Y%m%d")
			local day_n = tonumber(atlas_gt_scalar("SELECT COUNT(*) FROM polaris_explore WHERE day = '" .. today .. "'")) or 0
			if day_n < 24 then
				atlas_gt_sql("INSERT OR IGNORE INTO polaris_explore (cc, col, day, ts) VALUES ('" ..
					atlas_q(cc) .. "', " .. col .. ", '" .. today .. "', " .. now .. ")")
			else
				extra = "daily_cap"
			end
		end
	elseif act == "egg" then
		atlas_gt_sql("UPDATE polaris_cert SET egg = 1 WHERE id = 1")
	elseif act == "quiz_get" then
		math.randomseed(now + math.floor(os.clock() * 1000))
		local qs = atlas_polaris_make_quiz(lit)
		if not qs then ok, extra = false, "quiz_unavailable"
		else extra = { questions = qs } end
	elseif act == "quiz_post" then
		local function split_nums(s)
			local t = {}
			for tok in tostring(s or ""):gmatch("%d+") do t[#t + 1] = tonumber(tok) end
			return t
		end
		local qids, picks = split_nums(http.formvalue("qids")), split_nums(http.formvalue("picks"))
		if #qids ~= 3 or #picks ~= 3 then
			ok, extra = false, "bad_quiz"
		else
			local right = 0
			for i = 1, 3 do
				local row = atlas_gt_sql("SELECT ai, passed FROM polaris_quiz WHERE qid = " .. qids[i]):gsub("[\r\n]+$", "")
				local ai, passed = row:match("^(%d+)|(%d+)$")
				if ai and tonumber(ai) == picks[i] then
					right = right + 1
					if passed and tonumber(passed) == 0 then
						atlas_gt_sql("UPDATE polaris_quiz SET passed = 1 WHERE qid = " .. qids[i])
					end
				end
			end
			extra = { correct = right }
			if right == 3 then atlas_gt_sql("UPDATE polaris_cert SET quiz = 1 WHERE id = 1") end
		end
	elseif act == "endorse" then
		local before = atlas_polaris_read()
		local star = tonumber(http.formvalue("star")) or 0
		if not before.endorse_open then ok, extra = false, "not_unlocked"
		elseif star < 1 or star > 5 then ok, extra = false, "bad_star"
		else atlas_gt_sql("UPDATE polaris_cert SET endorse = " .. math.floor(star) .. " WHERE id = 1") end
	else
		ok, extra = false, "bad_action"
	end
	local pl = atlas_polaris_read()
	local resp = { ok = ok, polaris = pl }
	if type(extra) == "table" then
		for k, v in pairs(extra) do resp[k] = v end
	elseif extra then resp.error = extra end
	http.prepare_content("application/json")
	http.write_json(resp)
end
