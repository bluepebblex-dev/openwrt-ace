# 将输入（带前缀的流）解析为：
#   新状态 + 访问事件 JSON + 活跃连接 JSON + 今日聚合(day 单元) + 本秒新 IP 列表
# 输入行：
#   D <ip> <domain>                  DNS 映射
#   S <key> <up> <down> <first_ts>   上一次的状态
#   I <ip> <cc>                      IP → 国家码缓存（cc 可为空）
#   P <date> <hour> <cc> <src>       今日聚合的设备去重集合（跨秒保持）
#   A <date> <hour> <cc> <cnt> <up> <dn>   上一次的今日聚合单元
#   C <conntrack 行>                 /proc/net/nf_conntrack 原始行
# -v 变量：
#   TS now 的 epoch；LAN 前缀；TODAY YYYY-MM-DD；THOUR HH
#   STATEOUT / EVOUT / ACTOUT / DAYOUT / DAYDEVSOUT（输出文件）
#
# 注意：GeoIP 查询在 shell 侧「本批 parse 之前」完成，所以传入的 I 行
# （IP→cc 缓存）已覆盖本批全部 dst，事件与 day 单元的 cc 首秒即准确。
#
# 今日聚合口径（见 warp-map/atlas-detail/DESIGN.md §3）：
#   - 连接首次出现：该 (日,时,国家) 单元 count+1，设备去重
#   - 连接关闭：up/down 字节结算进「关闭时刻」所在单元（不双算）
#   - cc 未知（CDN 池 / 无国家条目）记入内部码 xx，UI 显示为「未识别」
#   - 只保留最近 2 个日期的单元与设备集（24h 热力条需要跨天）
BEGIN { now = TS + 0 }
$1 == "D" { if ($3 != "") dns[$2] = $3; next }
$1 == "S" { prev[$2] = 1; pup[$2] = $3 + 0; pdown[$2] = $4 + 0; pfirst[$2] = $5 + 0; next }
$1 == "I" { ccmap[$2] = (NF >= 3) ? $3 : ""; next }
# P/A 行文件（day-devs.tsv / day.tsv）是 tab 分隔（parse.awk 上一拍自己写的），
# 但这里走 default FS（whitespace，空格与 tab 都当分隔符）+ $2..$7 读取，
# 空格/tab 两种历史格式都兼容，也天然处理 "P "/"A " 前缀的分隔。
$1 == "P" {
    if (NF >= 5 && $5 != "") {
        pk = $2 SUBSEP $3 SUBSEP $4 SUBSEP $5
        if (!(pk in ps)) { ps[pk] = 1; gc_dev[$2 SUBSEP $3 SUBSEP $4]++ }
    }
    next
}
$1 == "A" {
    if (NF >= 7 && $4 != "") {
        ck = $2 SUBSEP $3 SUBSEP $4
        if (!(ck in has)) { has[ck] = 1; gc_cnt[ck] = 0; gc_up[ck] = 0; gc_dn[ck] = 0 }
        gc_cnt[ck] = $5 + 0
        gc_up[ck] = $6 + 0
        gc_dn[ck] = $7 + 0
    }
    next
}
$1 == "C" {
    proto = $4
    if (proto != "tcp" && proto != "udp") next
    ns = 0; nd = 0; nsp = 0; ndp = 0; nb = 0
    for (i = 1; i <= NF; i++) {
        f = $i
        if (f ~ /^src=/)        { ns++;  src[ns] = substr(f, 5) }
        else if (f ~ /^dst=/)   { nd++;  dst[nd] = substr(f, 5) }
        else if (f ~ /^sport=/) { nsp++; sport[nsp] = substr(f, 7) }
        else if (f ~ /^dport=/) { ndp++; dport[ndp] = substr(f, 7) }
        else if (f ~ /^bytes=/) { nb++;  bytes[nb] = substr(f, 7) + 0 }
    }
    if (ns < 1 || nd < 1 || nsp < 1 || ndp < 1 || nb < 1) next
    s = src[1]; d = dst[1]; sp = sport[1]; dp = dport[1]
    if (s !~ ("^" LAN "\\.")) next
    if (s == LAN ".1") next
    if (dp == "53") next
    if (d ~ /^127\./ || d ~ /^10\./ || d ~ /^192\.168\./ || d ~ /^172\.(1[6-9]|2[0-9]|3[01])\./ || d ~ /^198\.18\./ || d ~ /^169\.254\./ || d ~ /^0\./) next
    key = s "|" sp "|" d "|" dp "|" proto
    up = bytes[1]; down = (nb >= 2) ? bytes[2] : 0
    cur[key] = 1; cup[key] = up; cdown[key] = down
    if (!(key in prev)) {
        cfirst[key] = now
        n++
        ev_id[n] = now "_" n
        ev_src[n] = s; ev_ip[n] = d; ev_port[n] = dp; ev_proto[n] = proto
        ev_dom[n] = (d in dns) ? dns[d] : ""
        ev_up[n] = up; ev_down[n] = down
        ev_cc[n] = (d in ccmap) ? ccmap[d] : ""
        ev_state[n] = ($0 ~ /UNREPLIED/) ? "new" : "active"
        addcell(TODAY, THOUR, ccx(d), s, 1, 0, 0)
    } else {
        cfirst[key] = pfirst[key] ? pfirst[key] : now
    }
    next
}
function ccx(ip) {
    c = (ip in ccmap) ? ccmap[ip] : ""
    return (c == "") ? "xx" : c
}
function addcell(dd, hh, c, srcs, inc_cnt, inc_up, inc_dn,   ck, pk) {
    ck = dd SUBSEP hh SUBSEP c
    if (!(ck in has)) { has[ck] = 1; gc_cnt[ck] = 0; gc_up[ck] = 0; gc_dn[ck] = 0 }
    gc_cnt[ck] += inc_cnt
    gc_up[ck] += inc_up
    gc_dn[ck] += inc_dn
    if (inc_cnt > 0) {
        pk = ck SUBSEP srcs
        if (!(pk in ps)) { ps[pk] = 1; gc_dev[ck]++ }
    }
}
END {
    # 新状态
    for (k in cur) printf "%s %d %d %d\n", k, cup[k], cdown[k], cfirst[k] > STATEOUT
    # 已关闭的连接
    for (k in prev) {
        if (!(k in cur)) {
            split(k, a, "|")
            n++
            ev_id[n] = now "_" n
            ev_src[n] = a[1]; ev_ip[n] = a[3]; ev_port[n] = a[4]; ev_proto[n] = a[5]
            ev_dom[n] = (a[3] in dns) ? dns[a[3]] : ""
            ev_up[n] = pup[k]; ev_down[n] = pdown[k]
            ev_cc[n] = (a[3] in ccmap) ? ccmap[a[3]] : ""
            ev_state[n] = "closed"
            addcell(TODAY, THOUR, ccx(a[3]), a[1], 0, pup[k], pdown[k])
        }
    }
    # 事件逐行写 JSONL（供环形缓冲）；cc 空 = 本秒刚出现、GeoIP 还没回填
    for (i = 1; i <= n; i++) {
        printf "{\"id\":\"%s\",\"t\":%d,\"src\":\"%s\",\"domain\":\"%s\",\"ip\":\"%s\",\"cc\":\"%s\",\"port\":\"%s\",\"proto\":\"%s\",\"up\":%d,\"down\":%d,\"state\":\"%s\"}\n",
            ev_id[i], now, ev_src[i], ev_dom[i], ev_ip[i], ev_cc[i], ev_port[i], ev_proto[i], ev_up[i], ev_down[i], ev_state[i] > EVOUT
    }
    # 今日聚合：只保留最近 2 个日期
    ndd = 0
    for (ck in has) { split(ck, a, SUBSEP); if (!(a[1] in dseen)) { dseen[a[1]] = 1; ndd++; dlist[ndd] = a[1] } }
    for (i = 2; i <= ndd; i++) { v = dlist[i]; j = i - 1; while (j >= 1 && dlist[j] > v) { dlist[j + 1] = dlist[j]; j-- } dlist[j + 1] = v }
    keep1 = (ndd >= 1) ? dlist[ndd] : ""
    keep2 = (ndd >= 2) ? dlist[ndd - 1] : ""
    for (ck in has) {
        split(ck, a, SUBSEP)
        if (a[1] != keep1 && a[1] != keep2) continue
        printf "%s\t%s\t%s\t%d\t%d\t%d\t%d\n", a[1], a[2], a[3], gc_cnt[ck], gc_up[ck], gc_dn[ck], gc_dev[ck] + 0 > DAYOUT
    }
    for (pk in ps) {
        split(pk, a, SUBSEP)
        if (a[1] != keep1 && a[1] != keep2) continue
        printf "%s\t%s\t%s\t%s\n", a[1], a[2], a[3], a[4] > DAYDEVSOUT
    }
    # 活跃连接（≥1KB，且限制最多 120 条，避免 feed 过大）
    m = 0
    for (k in cur) {
        if (cup[k] + cdown[k] >= 1024 && m < 120) {
            split(k, a, "|")
            m++
            ac_src[m] = a[1]; ac_ip[m] = a[3]; ac_port[m] = a[4]; ac_proto[m] = a[5]
            ac_dom[m] = (a[3] in dns) ? dns[a[3]] : ""
            ac_cc[m] = (a[3] in ccmap) ? ccmap[a[3]] : ""
            ac_up[m] = cup[k]; ac_down[m] = cdown[k]; ac_first[m] = cfirst[k]
        }
    }
    printf "[" > ACTOUT
    for (i = 1; i <= m; i++) {
        printf "%s{\"src\":\"%s\",\"domain\":\"%s\",\"ip\":\"%s\",\"cc\":\"%s\",\"port\":\"%s\",\"proto\":\"%s\",\"up\":%d,\"down\":%d,\"start\":%d}",
            (i > 1 ? "," : ""), ac_src[i], ac_dom[i], ac_ip[i], ac_cc[i], ac_port[i], ac_proto[i], ac_up[i], ac_down[i], ac_first[i] > ACTOUT
    }
    printf "]\n" > ACTOUT
}
