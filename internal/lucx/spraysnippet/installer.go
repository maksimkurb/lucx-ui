// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package spraysnippet

import (
	"fmt"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/lucx/addrpool"
)

// BootUnit loads the saved rules at boot on a systemd host; the timers only refresh and rotate them.
const bootUnit = "[Unit]\nDescription=Load lucx spray rules\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/etc/lucx/spray.sh boot\n\n[Install]\nWantedBy=multi-user.target\n"

const rotateLoop = "#!/bin/sh\n# lucx-ui: rotate the path every %d seconds on a host with no systemd timers.\nwhile :; do\n    /etc/lucx/spray.sh rotate\n    sleep %d\ndone\n"

// RenderInstaller builds the single POSIX sh script that is both the installer (piped from the
// panel) and the persisted /etc/lucx/spray.sh. It dispatches subcommands and keeps all state in
// /etc/lucx/spray.conf plus /etc/lucx/spray.nft.
func RenderInstaller(p Params) (string, error) {
	p.Format = FormatOpenWrt
	ow, err := Render(p)
	if err != nil {
		return "", err
	}
	p.Format = FormatNft
	lx, err := Render(p)
	if err != nil {
		return "", err
	}
	_ = ow
	_ = lx

	interval := p.IntervalSec
	if interval == 0 {
		interval = 60
	}
	var w strings.Builder
	w.WriteString(installerHead)
	fmt.Fprintf(&w, "PORT='%d'\nTABLE='%s'\nROTATE='%s'\nREFRESH='%s'\n", p.ClientListen, p.table(), yesNo(p.Pick == "interval"), yesNo(p.FetchURL != ""))
	fmt.Fprintf(&w, "REPLY='%s'\nSRC='%s'\nSPORT='%d'\nFAMILY='%s'\n", yesNo(p.Lane != addrpool.LaneHop), p.canonical(), p.ServerPort, map[bool]string{true: "ipv6", false: "ipv4"}[p.V6])
	fmt.Fprintf(&w, "INTERVAL='%d'\n", interval)
	base, announce := poolURLs(p)
	fmt.Fprintf(&w, "BASE='%s'\nPOOLURL='%s'\nPOOLMODE='%s'\nPOOLFIXED='%s'\nexport BASE POOLURL\n", base, announce, poolDefaultMode(p), poolFixedList(p))
	// embedded rules text is written to spray.nft at install time.
	w.WriteString("nft_rules() {\n")
	heredoc(&w, "cat", ow.Nft)
	w.WriteString("\n}\n\n")
	// pool detection functions.
	w.WriteString(poolScript())
	w.WriteString("\n")
	// refresh implementation.
	w.WriteString(refreshFunc(p))
	w.WriteString("\n")
	// rotate implementation.
	w.WriteString("rotate_run() {\n")
	w.WriteString(rotateScript(p))
	w.WriteString("}\n\n")
	w.WriteString(installerLib)
	w.WriteString(installerTail(p))
	return w.String(), nil
}

func poolURLs(p Params) (base, announce string) {
	base = laneBaseURL(p.FetchURL)
	if base == "" {
		return "", ""
	}
	return base, strings.Replace(base, "/spray.nft", "/spray-pool", 1)
}

func poolDefaultMode(p Params) string {
	if p.ClientPool != nil && len(p.ClientPool.Prefixes) > 0 {
		return "fixed"
	}
	return "off"
}

func poolFixedList(p Params) string {
	if p.ClientPool == nil {
		return ""
	}
	list := make([]string, len(p.ClientPool.Prefixes))
	for i, x := range p.ClientPool.Prefixes {
		list[i] = x.String()
	}
	return strings.Join(list, ",")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func putFile(w *strings.Builder, f File) { putFileIn(w, f, "    ") }

func putFileIn(w *strings.Builder, f File, ind string) {
	mode := "644"
	if f.Exec {
		mode = "755"
	}
	w.WriteString(ind)
	heredoc(w, fmt.Sprintf("put \"$ROOT%s\" %s", f.Path, mode), f.Content)
	w.WriteString("\n")
}

func heredoc(w *strings.Builder, cmd, body string) {
	d := "LUCX_EOF"
	for strings.Contains("\n"+body, "\n"+d+"\n") || strings.HasSuffix(body, "\n"+d) {
		d += "_X"
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	fmt.Fprintf(w, "%s <<'%s'\n%s%s", cmd, d, body, d)
}

func refreshFunc(p Params) string {
	base := laneBaseURL(p.FetchURL)
	return fmt.Sprintf(`refresh_run() {
tmp=/tmp/lucx-spray.nft.new
[ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
[ -r /etc/lucx/pool.sh ] 2>/dev/null && . /etc/lucx/pool.sh
q=''
if lucx_pool_detect 2>/dev/null; then
    q="&clientPool=$LUCX_POOLS&clientMain=$LUCX_MAIN"
    lucx_announce 2>/dev/null || true
fi
url="%s$q"
if command -v curl >/dev/null 2>&1; then
    printf 'url = "%%s"\n' "$url" | curl -fsS -K - -o "$tmp"
else
    wget -qO "$tmp" "$url"
fi || { rm -f "$tmp"; return 1; }
nft -c -f "$tmp" || { rm -f "$tmp"; return 1; }
if [ "$(md5sum < "$tmp")" != "$(md5sum < /etc/lucx/spray.nft 2>/dev/null)" ]; then
    cp "$tmp" /etc/lucx/.spray.nft.new && mv /etc/lucx/.spray.nft.new /etc/lucx/spray.nft
fi
nft -f "$tmp"
rc=$?
rm -f "$tmp"
return $rc
}
`, base)
}

const installerHead = `#!/bin/sh
# lucx-ui router rules: single script. install is the default action.
if [ -z "${LUCX_ROOT:-}" ] && [ "$(id -u 2>/dev/null)" != "0" ]; then
    printf 'lucx: run this as root\n' >&2
    exit 1
fi
#   install or update:  curl -fsSL '<this URL>' | sh
#   remove:             curl -fsSL '<this URL>' | sh -s -- uninstall
#   refresh:            /etc/lucx/spray.sh refresh
#   rotate:             /etc/lucx/spray.sh rotate
#   diagnostics:        /etc/lucx/spray.sh diag
if [ -z "${LUCX_BOOTSTRAPPED:-}" ]; then
    export LUCX_BOOTSTRAPPED=1
    _tmp=/tmp/lucx-spray.$$
    cat > "$_tmp"
    chmod 700 "$_tmp"
    exec /bin/sh "$_tmp" "$@"
fi
`

const installerLib = `
# bootstrap: source persisted config if present.
[ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf

ROOT="${LUCX_ROOT:-}"
DIR="$ROOT/etc/lucx"
MODE=install
POOLARG=''
case "${1:-}" in
    install) shift ;;
    refresh) MODE=refresh; shift ;;
    rotate) MODE=rotate; shift ;;
    rotate-loop) MODE=rotate-loop; shift ;;
    boot) MODE=boot; shift ;;
    fw-open) MODE=fw-open; shift ;;
    fw-close) MODE=fw-close; shift ;;
    diag|--diag) MODE=diag; shift ;;
    status) MODE=status; shift ;;
    uninstall|--uninstall) MODE=uninstall; shift ;;
    help|--help|-h) MODE=help; shift ;;
esac
while [ $# -gt 0 ]; do
    case "$1" in
        --uninstall) MODE=uninstall ;;
        --diag) MODE=diag ;;
        --client-pool=*) POOLARG=${1#*=} ;;
        --client-pool)
            shift
            [ $# -gt 0 ] || { printf 'lucx: --client-pool needs auto, a prefix list or off\n' >&2; exit 2; }
            POOLARG=$1
            ;;
        -h | --help) MODE=help ;;
        *) printf 'lucx: unknown option %s\n' "$1" >&2; exit 2 ;;
    esac
    shift
done

say() { printf '%s\n' "$*"; }
die() { printf 'lucx: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

write_pool_conf() {
    case "$POOLARG" in
        off | '') pm=off; pf='' ;;
        auto) pm=auto; pf='' ;;
        *) pm=fixed; pf=$POOLARG ;;
    esac
    POOLMODE=$pm
    POOLFIXED=$pf
}

write_conf() {
    mkdir -p "$DIR" || die "cannot create $DIR"
    {
        printf "PORT='%s'\nTABLE='%s'\nROTATE='%s'\nREFRESH='%s'\n" "$PORT" "$TABLE" "$ROTATE" "$REFRESH"
        printf "REPLY='%s'\nSRC='%s'\nSPORT='%s'\nFAMILY='%s'\n" "$REPLY" "$SRC" "$SPORT" "$FAMILY"
        printf "INTERVAL='%s'\nBASE='%s'\nPOOLURL='%s'\n" "$INTERVAL" "$BASE" "$POOLURL"
        printf "POOLMODE='%s'\nPOOLFIXED='%s'\nFW='%s'\n" "$POOLMODE" "$POOLFIXED" "$FW"
    } > "$DIR/spray.conf"
}

cron_drop() {
    have crontab || return 0
    crontab -l 2>/dev/null | grep -v '# lucx-spray' | crontab - 2>/dev/null
    return 0
}

cron_add() {
    have crontab || return 1
    { crontab -l 2>/dev/null | grep -v '# lucx-spray'; for l in "$@"; do printf '%s # lucx-spray\n' "$l"; done; } | crontab -
}

need_root() {
    [ -n "$ROOT" ] || [ "$(id -u)" = 0 ] || die "run this as root"
}

detect() {
    OS=linux
    [ -f "$ROOT/etc/openwrt_release" ] && OS=openwrt
    HAS_SYSTEMD=no
    if [ "$OS" = linux ] && have systemctl && [ -d "$ROOT/run/systemd/system" ]; then
        HAS_SYSTEMD=yes
    fi
}

sockets() {
    if have ss; then ss "$1" 2>/dev/null; else netstat "$1" 2>/dev/null; fi
}

check_port() {
    [ -n "$PORT" ] && [ "$PORT" != 0 ] || return 0
    if ! have ss && ! have netstat; then
        say "lucx: warning: neither ss nor netstat is installed, UDP port $PORT was not checked"
        return 0
    fi
    if [ -f "$DIR/spray.port" ] && [ "$(cat "$DIR/spray.port")" = "$PORT" ]; then
        return 0
    fi
    sockets -lun | awk -v p="$PORT" '{ n = split($4, a, ":"); if (a[n] == p) f = 1 } END { exit !f }' || return 0
    for t in awg wg; do
        have "$t" || continue
        "$t" show all listen-port 2>/dev/null | awk -v p="$PORT" '$2 == p { f = 1 } END { exit !f }' && return 0
    done
    owner=$(sockets -lunp | awk -v p="$PORT" '{ n = split($4, a, ":"); if (a[n] == p) print }')
    if printf '%s' "$owner" | grep -Eqi 'awg|amnezia|wireguard|wg' || [ -n "${LUCX_ASSUME_TUNNEL:-}" ]; then
        return 0
    fi
    die "UDP port $PORT is already in use on this host, and the rules need it for the AWG client. Nothing was changed. Change the listen port of this client in the panel (the client's \"Listen port\"), then run this command again. If the port belongs to your AWG tunnel itself, run it again with LUCX_ASSUME_TUNNEL=1."
}

FW=none
fw_open() {
    FW=none
    [ "$REPLY" = yes ] || return 0
    if have ufw && ufw status 2>/dev/null | grep -qi '^Status: active'; then
        ufw allow in proto udp from "$SRC" port "$SPORT" to any port "$PORT" comment lucx-spray >/dev/null 2>&1 || say "lucx: warning: ufw refused the rule for the replies from $SRC port $SPORT"
        FW=ufw
    elif have firewall-cmd && firewall-cmd --state >/dev/null 2>&1; then
        rich="rule family=\"$FAM\" source address=\"$SRC\" port port=\"$PORT\" protocol=\"udp\" accept"
        [ "$FAMILY" = ipv6 ] || fam=ipv4
        firewall-cmd --permanent --add-rich-rule="$rich" >/dev/null 2>&1 || say "lucx: warning: firewalld refused the rule for the replies from $SRC"
        firewall-cmd --add-rich-rule="$rich" >/dev/null 2>&1
        FW=firewalld
    elif have iptables || have ip6tables; then
        FW=iptables
        bin=iptables
        [ "$FAMILY" = ipv6 ] && bin=ip6tables
        rule="-s $SRC -p udp --sport $SPORT --dport $PORT -m comment --comment lucx-spray-installer -j ACCEPT"
        if have "$bin"; then
            "$bin" -w 5 -C INPUT $rule 2>/dev/null || "$bin" -w 5 -I INPUT 1 $rule
        fi
    fi
    printf '%s\n' "$FW" > "$DIR/spray.fw" 2>/dev/null
}

fw_close() {
    [ "$REPLY" = yes ] || return 0
    if have ufw; then
        ufw delete allow in proto udp from "$SRC" port "$SPORT" to any port "$PORT" >/dev/null 2>&1
    fi
    if have firewall-cmd; then
        rich="rule family=\"$FAM\" source address=\"$SRC\" port port=\"$PORT\" protocol=\"udp\" accept"
        firewall-cmd --permanent --remove-rich-rule="$rich" >/dev/null 2>&1
        firewall-cmd --remove-rich-rule="$rich" >/dev/null 2>&1
    fi
    if [ "$FW" = iptables ]; then
        bin=iptables
        [ "$FAMILY" = ipv6 ] && bin=ip6tables
        rule="-s $SRC -p udp --sport $SPORT --dport $PORT -m comment --comment lucx-spray-installer -j ACCEPT"
        if have "$bin"; then
            while "$bin" -w 5 -D INPUT $rule 2>/dev/null; do :; done
        fi
    fi
    rm -f "$DIR/spray.fw"
    return 0
}

FAM=ipv4
[ "$FAMILY" = ipv6 ] && FAM=ipv6

migrate_old() {
    # remove obsolete files from previous multi-file installs
    rm -f "$ROOT/etc/lucx/uci.sh" "$ROOT/etc/lucx/refresh.sh" "$ROOT/etc/lucx/pool.sh" \
        "$ROOT/etc/lucx/rotate.sh" "$ROOT/etc/lucx/rotate-loop.sh" "$ROOT/etc/lucx/fw.sh" \
        "$ROOT/etc/lucx/spray.port" "$ROOT/etc/lucx/spray.pool" "$ROOT/etc/lucx/spray.fw" \
        "$ROOT/etc/lucx/.spray.nft.new"
    # old init.d
    if [ -x "$ROOT/etc/init.d/lucx-spray" ]; then
        "$ROOT/etc/init.d/lucx-spray" disable 2>/dev/null
        "$ROOT/etc/init.d/lucx-spray" stop 2>/dev/null
    fi
    rm -f "$ROOT/etc/init.d/lucx-spray"
    # old systemd units
    if have systemctl; then
        for u in lucx-spray.timer lucx-rotate.timer lucx-spray-load.service lucx-spray.service lucx-rotate.service; do
            systemctl disable --now "$u" >/dev/null 2>&1
        done
    fi
    rm -f "$ROOT"/etc/systemd/system/lucx-spray.service "$ROOT"/etc/systemd/system/lucx-spray.timer \
        "$ROOT"/etc/systemd/system/lucx-rotate.service "$ROOT"/etc/systemd/system/lucx-rotate.timer \
        "$ROOT"/etc/systemd/system/lucx-spray-load.service
    have systemctl && systemctl daemon-reload >/dev/null 2>&1
    pkill -f rotate-loop.sh 2>/dev/null
    cron_drop
}

do_install() {
    detect
    need_root
    have nft || die "nft not found: install nftables"
    MODE_POOLARG="${POOLARG:-$POOLMODE}"
    [ -n "$MODE_POOLARG" ] || MODE_POOLARG=$POOLMODE
    [ -n "$POOLARG" ] || POOLARG=$POOLMODE
    if [ "$REFRESH" != yes ] && [ "$POOLARG" != off ] && [ "$POOLARG" != '' ]; then
        say "lucx: warning: the rules have no fetch URL, so the client pool needs a manual update; set a rules URL in the panel"
    fi
    check_port
    mkdir -p "$DIR" || die "cannot create $DIR"
    [ "$POOLMODE" = fixed ] && [ -z "$POOLARG" ] && POOLARG="$POOLFIXED"
    write_pool_conf
    FW=none
    migrate_old
    # write rules
    nft_rules > "$DIR/spray.nft.new"
    out=$(nft -c -f "$DIR/spray.nft.new" 2>&1) || { rm -f "$DIR/spray.nft.new"; die "nft rejects the rules: $out"; }
    mv "$DIR/spray.nft.new" "$DIR/spray.nft" || die "cannot install $DIR/spray.nft"
    # write script itself
    cp "$0" "$DIR/spray.sh" 2>/dev/null || cat "$0" > "$DIR/spray.sh"
    chmod 755 "$DIR/spray.sh"
    write_conf
    # firewall
    fw_open
    write_conf
    # openwrt
    if [ "$OS" = openwrt ]; then
        have uci || die "uci not found: this does not look like OpenWrt"
        uci -q delete firewall.lucx_spray_inc
        uci set firewall.lucx_spray_inc=include
        uci set firewall.lucx_spray_inc.type='nftables'
        uci set firewall.lucx_spray_inc.path='/etc/lucx/spray.nft'
        uci set firewall.lucx_spray_inc.position='ruleset-post'
        uci -q delete firewall.lucx_spray
        uci set firewall.lucx_spray=rule
        uci set firewall.lucx_spray.name='lucx-spray-replies'
        uci set firewall.lucx_spray.src='wan'
        uci set firewall.lucx_spray.proto='udp'
        uci set firewall.lucx_spray.family="$FAMILY"
        uci set firewall.lucx_spray.src_ip="$SRC"
        uci set firewall.lucx_spray.src_port="$SPORT"
        [ -n "$PORT" ] && [ "$PORT" != 0 ] && uci set firewall.lucx_spray.dest_port="$PORT"
        uci set firewall.lucx_spray.target='ACCEPT'
        uci commit firewall
        /etc/init.d/firewall reload 2>/dev/null
        if [ "$ROTATE" = yes ]; then
            cat > "$ROOT/etc/init.d/lucx-spray" <<'INIT'
#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
    procd_open_instance
    procd_set_param command /etc/lucx/spray.sh rotate-loop
    procd_set_param respawn
    procd_close_instance
}
INIT
            chmod 755 "$ROOT/etc/init.d/lucx-spray"
            "$ROOT/etc/init.d/lucx-spray" enable 2>/dev/null
            "$ROOT/etc/init.d/lucx-spray" restart 2>/dev/null
        fi
        # cron refresh
        if [ "$REFRESH" = yes ]; then
            cron_add "*/10 * * * * /etc/lucx/spray.sh refresh"
            have crontab && { /etc/init.d/cron enable 2>/dev/null; /etc/init.d/cron restart 2>/dev/null; }
        fi
    else
        # linux
        fw_open
        nft -f "$DIR/spray.nft" || die "nft could not load the rules"
        if [ "$HAS_SYSTEMD" = yes ]; then
            systemctl daemon-reload
            cat > "$ROOT/etc/systemd/system/lucx-spray-load.service" <<UNIT
[Unit]
Description=Load lucx spray rules
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/etc/lucx/spray.sh boot

[Install]
WantedBy=multi-user.target
UNIT
            systemctl enable lucx-spray-load.service >/dev/null 2>&1
            if [ "$REFRESH" = yes ]; then
                cat > "$ROOT/etc/systemd/system/lucx-spray.service" <<'UNIT'
[Unit]
Description=Refresh lucx spray rules

[Service]
Type=oneshot
ExecStart=/etc/lucx/spray.sh refresh
UNIT
                cat > "$ROOT/etc/systemd/system/lucx-spray.timer" <<'UNIT'
[Unit]
Description=Refresh lucx spray rules

[Timer]
OnBootSec=30
OnUnitActiveSec=10min

[Install]
WantedBy=timers.target
UNIT
                systemctl enable --now lucx-spray.timer >/dev/null 2>&1
            fi
            if [ "$ROTATE" = yes ]; then
                cat > "$ROOT/etc/systemd/system/lucx-rotate.service" <<'UNIT'
[Unit]
Description=Rotate lucx spray path

[Service]
Type=oneshot
ExecStart=/etc/lucx/spray.sh rotate
UNIT
                cat > "$ROOT/etc/systemd/system/lucx-rotate.timer" <<UNIT
[Unit]
Description=Rotate lucx spray path

[Timer]
OnBootSec=5
OnUnitActiveSec=${INTERVAL}s
AccuracySec=1s

[Install]
WantedBy=timers.target
UNIT
                systemctl enable --now lucx-rotate.timer >/dev/null 2>&1
            fi
        else
            set -- "@reboot /etc/lucx/spray.sh boot"
            [ "$FW" = iptables ] && set -- "$@" "@reboot /etc/lucx/spray.sh fw-open"
            [ "$REFRESH" = yes ] && set -- "$@" "*/10 * * * * /etc/lucx/spray.sh refresh"
            [ "$ROTATE" = yes ] && set -- "$@" "@reboot nohup /etc/lucx/spray.sh rotate-loop >/dev/null 2>&1 &"
            if cron_add "$@"; then
                :
            else
                say "lucx: warning: neither systemd nor cron found, the rules are loaded now but will not survive a reboot"
            fi
            if [ "$ROTATE" = yes ]; then
                pkill -f 'spray.sh rotate-loop' 2>/dev/null
                nohup /etc/lucx/spray.sh rotate-loop >/dev/null 2>&1 &
            fi
        fi
    fi
    printf '%s\n' "$PORT" > "$DIR/spray.port"
    if [ "$REFRESH" = yes ]; then
        /etc/lucx/spray.sh refresh || say "lucx: warning: could not refetch the rules with the client pool; the rules without it are loaded"
    fi
    say "lucx: rules installed ($OS). The path is picked by the rules, the tunnel itself stays untouched."
    if [ "$POOLARG" != off ] && [ "$POOLARG" != '' ]; then
        say "lucx: client address pool mode: $POOLARG (change it by re-running with --client-pool)"
    fi
    if [ -n "$PORT" ] && [ "$PORT" != 0 ]; then
        say "lucx: your AWG client must use ListenPort = $PORT (the exported client config already has it)."
    fi
}

do_refresh() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    refresh_run
}

do_rotate() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    rotate_run
}

do_rotate_loop() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    while :; do
        /etc/lucx/spray.sh rotate
        sleep "$INTERVAL"
    done
}

do_boot() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    nft -f /etc/lucx/spray.nft 2>/dev/null
    /etc/lucx/spray.sh fw-open 2>/dev/null || true
}

do_fw_open() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    fw_open
    write_conf
}

do_fw_close() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    fw_close
}

do_diag() {
    need_root
    have nft || die "nft not found"
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    nft list table inet "$TABLE" >/dev/null 2>&1 || die "the rules are not loaded; install them first"
    say "lucx spray diagnostics (counters since the table was loaded):"
    nft list table inet "$TABLE" | grep 'comment "lucx ' | while IFS= read -r line; do
        stage=$(printf '%s' "$line" | sed -n 's/.*comment "lucx \([^"]*\)".*/\1/p')
        pkts=$(printf '%s' "$line" | sed -n 's/.*counter packets \([0-9][0-9]*\) bytes [0-9][0-9]*.*/\1/p')
        bytes=$(printf '%s' "$line" | sed -n 's/.*counter packets [0-9][0-9]* bytes \([0-9][0-9]*\).*/\1/p')
        [ -n "$stage" ] && say "  $stage: packets ${pkts:-0} bytes ${bytes:-0}"
    done
    for s in seen_req seen_rep; do
        n=$(nft -j list set inet "$TABLE" "$s" 2>/dev/null | grep -o '"val"' | wc -l | tr -d ' ')
        say "  distinct entries in $s (address . port): $((n / 2))"
    done
}

do_status() {
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    if nft list table inet "$TABLE" >/dev/null 2>&1; then
        say "lucx spray: loaded (table $TABLE)"
    else
        say "lucx spray: not loaded"
    fi
}

do_uninstall() {
    detect
    need_root
    [ -r /etc/lucx/spray.conf ] && . /etc/lucx/spray.conf
    if have uci; then
        uci -q delete firewall.lucx_spray_inc
        uci -q delete firewall.lucx_spray
        uci commit firewall
        [ -x /etc/init.d/firewall ] && /etc/init.d/firewall reload
    fi
    if [ -x "$ROOT/etc/init.d/lucx-spray" ]; then
        "$ROOT/etc/init.d/lucx-spray" disable 2>/dev/null
        "$ROOT/etc/init.d/lucx-spray" stop 2>/dev/null
    fi
    if have systemctl; then
        for u in lucx-spray.timer lucx-rotate.timer lucx-spray-load.service lucx-spray.service lucx-rotate.service; do
            systemctl disable --now "$u" >/dev/null 2>&1
        done
    fi
    pkill -f 'spray.sh rotate-loop' 2>/dev/null
    fw_close
    cron_drop
    if have nft; then nft delete table inet "$TABLE" 2>/dev/null; fi
    rm -f "$ROOT/etc/init.d/lucx-spray" "$ROOT"/etc/systemd/system/lucx-spray.service "$ROOT"/etc/systemd/system/lucx-spray.timer \
        "$ROOT"/etc/systemd/system/lucx-rotate.service "$ROOT"/etc/systemd/system/lucx-rotate.timer "$ROOT"/etc/systemd/system/lucx-spray-load.service
    have systemctl && systemctl daemon-reload >/dev/null 2>&1
    rm -f "$DIR/spray.nft" "$DIR/spray.nft.new" "$DIR/spray.sh" "$DIR/spray.conf" "$DIR/spray.port" \
        "$DIR/spray.pool" "$DIR/spray.fw" "$DIR/fw.sh" "$DIR/uci.sh" "$DIR/refresh.sh" "$DIR/rotate.sh" \
        "$DIR/rotate-loop.sh" "$DIR/pool.sh" "$DIR/.spray.nft.new"
    rmdir "$DIR" 2>/dev/null
    say "lucx: rules removed."
}

case "$MODE" in
    install) do_install ;;
    refresh) do_refresh ;;
    rotate) do_rotate ;;
    rotate-loop) do_rotate_loop ;;
    boot) do_boot ;;
    fw-open) do_fw_open ;;
    fw-close) do_fw_close ;;
    diag) do_diag ;;
    status) do_status ;;
    uninstall) do_uninstall ;;
    help) say "usage: /etc/lucx/spray.sh [install|refresh|rotate|rotate-loop|boot|fw-open|fw-close|diag|status|uninstall|--help]"; exit 0 ;;
    *) say "usage: /etc/lucx/spray.sh [install|refresh|rotate|rotate-loop|boot|fw-open|fw-close|diag|status|uninstall|--help]"; exit 0 ;;
esac
`

func installerTail(p Params) string {
	// bootUnit content is written via printf in do_install; keep variable available.
	_ = bootUnit
	_ = rotateLoop
	_ = p
	return ""
}

func fwScript(p Params) string { return "" }
func poolScript() string {
	return `#!/bin/sh
# lucx-ui client address pool: detect it, announce it and add it to the lane URL.
LUCX_POOLMODE='off'
LUCX_POOLFIXED=''
LUCX_POOLS=''
LUCX_MAIN=''
[ -r /etc/lucx/spray.pool ] && . /etc/lucx/spray.pool

lucx_main_addr() {
    dev=$(ip -6 route show default 2>/dev/null | sed -n 's/.*dev \([^ ]*\).*/\1/p' | head -n 1)
    [ -n "$dev" ] || return 1
    src=$(ip -6 route get 2606:4700:4700::1111 2>/dev/null | sed -n 's/.* src \([0-9a-fA-F:]*\).*/\1/p' | head -n 1)
    if [ -z "$src" ]; then
        src=$(ip -6 addr show dev "$dev" scope global 2>/dev/null | sed -n 's/.*inet6 \([0-9a-fA-F:]*\)\/[0-9][0-9]* .*/\1/p' | head -n 1)
    fi
    [ -n "$src" ] || return 1
    printf '%s' "$src"
}

# lucx_pool_ip reads the global IPv6 prefixes of the default route interface.
lucx_pool_ip() {
    dev=$(ip -6 route show default 2>/dev/null | sed -n 's/.*dev \([^ ]*\).*/\1/p' | head -n 1)
    [ -n "$dev" ] || return 1
    LUCX_MAIN=$(lucx_main_addr) || LUCX_MAIN=''
    list=$(ip -6 addr show dev "$dev" scope global 2>/dev/null | sed -n 's/.*inet6 \([0-9a-fA-F:]*\/[0-9][0-9]*\) .*/\1/p' | grep -v '/128$' | tr '\n' ',')
    [ -n "$list" ] || list=$(ip -6 addr show dev "$dev" scope global 2>/dev/null | sed -n 's/.*inet6 \([0-9a-fA-F:]*\/[0-9][0-9]*\) .*/\1/p' | tr '\n' ',')
    LUCX_POOLS=${list%,}
    [ -n "$LUCX_POOLS" ] || return 1
    [ -n "$LUCX_MAIN" ] || LUCX_MAIN=$(printf '%s' "${LUCX_POOLS%%,*}" | sed 's#/.*##')
}

# lucx_pool_auto prefers the delegated prefix from ubus on OpenWrt, then the interface prefixes.
lucx_pool_auto() {
    if command -v ubus >/dev/null 2>&1; then
        st=''
        for i in wan6 wan; do
            st=$(ubus call "network.interface.$i" status 2>/dev/null) && [ -n "$st" ] && break
            st=''
        done
        if [ -n "$st" ]; then
            pfx=$(printf '%s' "$st" | grep -o '"ipv6-prefix":\[[^]]*\]' | grep -o '"address":"[0-9a-fA-F:]*","mask":[0-9][0-9]*' | sed 's/"address":"//; s/","mask":/\//')
            main=$(printf '%s' "$st" | grep -o '"ipv6-address":\[[^]]*\]' | grep -o '"address":"[0-9a-fA-F:]*"' | head -n 1 | sed 's/"address":"//; s/"//')
            [ -n "$pfx" ] || pfx=$(printf '%s' "$st" | grep -o '"address":"[0-9a-fA-F:]*","mask":[0-9][0-9]*' | sed 's/"address":"//; s/","mask":/\//' | grep -v '/128$')
            if [ -n "$pfx" ]; then
                LUCX_POOLS=$(printf '%s\n' "$pfx" | tr '\n' ',' | sed 's/,$//')
                LUCX_MAIN=$main
                [ -n "$LUCX_MAIN" ] || LUCX_MAIN=$(printf '%s' "${LUCX_POOLS%%,*}" | sed 's#/.*##')
            fi
        fi
    fi
    [ -n "$LUCX_POOLS" ] && [ -n "$LUCX_MAIN" ] && return 0
    lucx_pool_ip
}

lucx_pool_detect() {
    LUCX_POOLS=''
    LUCX_MAIN=''
    case "$LUCX_POOLMODE" in
        off | '') return 1 ;;
        auto) lucx_pool_auto || return 1 ;;
        *) LUCX_POOLS=$LUCX_POOLFIXED; LUCX_MAIN=$(lucx_main_addr) || LUCX_MAIN='' ;;
    esac
    [ -n "$LUCX_POOLS" ] && [ -n "$LUCX_MAIN" ] || return 1
    return 0
}

# lucx_announce reports the detected prefixes; the server accepts only those that contain
# the source address of the request, so a failure here is not fatal.
lucx_announce() {
    [ -n "$LUCX_POOLS" ] && [ -n "$POOLURL" ] || return 1
    json=$(printf '{"prefixes":["%s"]}' "$(printf '%s' "$LUCX_POOLS" | sed 's/,/","/g')")
    fam=''
    case "$LUCX_POOLS" in *:*) fam=-6 ;; *) fam=-4 ;; esac
    if command -v curl >/dev/null 2>&1; then
        curl -fsS $fam -X POST -H 'Content-Type: application/json' --data "$json" "$POOLURL" >/dev/null 2>&1 && return 0
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O /dev/null --header='Content-Type: application/json' --post-data="$json" "$POOLURL" 2>/dev/null && return 0
    fi
    return 1
}
`
}
