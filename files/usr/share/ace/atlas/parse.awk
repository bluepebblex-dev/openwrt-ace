# 将输入（带前缀的流）解析为：新状态 + 访问事件 JSON + 活跃连接 JSON
# 输入行：
#   D <ip> <domain>                  DNS 映射
#   S <key> <up> <down> <first_ts>   上一次的状态
#   C <conntrack 行>                 /proc/net/nf_conntrack 原始行
BEGIN { now = TS + 0 }
$1 == "D" { if ($3 != "") dns[$2] = $3; next }
$1 == "S" { prev[$2] = 1; pup[$2] = $3 + 0; pdown[$2] = $4 + 0; pfirst[$2] = $5 + 0; next }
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
        ev_state[n] = ($0 ~ /UNREPLIED/) ? "new" : "active"
    } else {
        cfirst[key] = pfirst[key] ? pfirst[key] : now
    }
    next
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
            ev_state[n] = "closed"
        }
    }
    # 事件逐行写 JSONL（供环形缓冲）
    for (i = 1; i <= n; i++) {
        printf "{\"id\":\"%s\",\"t\":%d,\"src\":\"%s\",\"domain\":\"%s\",\"ip\":\"%s\",\"port\":\"%s\",\"proto\":\"%s\",\"up\":%d,\"down\":%d,\"state\":\"%s\"}\n",
            ev_id[i], now, ev_src[i], ev_dom[i], ev_ip[i], ev_port[i], ev_proto[i], ev_up[i], ev_down[i], ev_state[i] > EVOUT
    }
    # 活跃连接（≥1KB，且限制最多 120 条，避免 feed 过大）
    m = 0
    for (k in cur) {
        if (cup[k] + cdown[k] >= 1024 && m < 120) {
            split(k, a, "|")
            m++
            ac_src[m] = a[1]; ac_ip[m] = a[3]; ac_port[m] = a[4]; ac_proto[m] = a[5]
            ac_dom[m] = (a[3] in dns) ? dns[a[3]] : ""
            ac_up[m] = cup[k]; ac_down[m] = cdown[k]; ac_first[m] = cfirst[k]
        }
    }
    printf "[" > ACTOUT
    for (i = 1; i <= m; i++) {
        printf "%s{\"src\":\"%s\",\"domain\":\"%s\",\"ip\":\"%s\",\"port\":\"%s\",\"proto\":\"%s\",\"up\":%d,\"down\":%d,\"start\":%d}",
            (i > 1 ? "," : ""), ac_src[i], ac_dom[i], ac_ip[i], ac_port[i], ac_proto[i], ac_up[i], ac_down[i], ac_first[i] > ACTOUT
    }
    printf "]\n" > ACTOUT
}
