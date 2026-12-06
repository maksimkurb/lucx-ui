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
const bootUnit = "[Unit]\nDescription=Load lucx spray rules\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/sh -c 'exec nft -f /etc/lucx/spray.nft'\nExecStartPost=-/etc/lucx/fw.sh\nExecStop=-/bin/sh -c 'nft delete table inet %s'\n\n[Install]\nWantedBy=multi-user.target\n"

const rotateLoop = "#!/bin/sh\n# lucx-ui: rotate the path every %d seconds on a host with no systemd timers.\nwhile :; do\n    /etc/lucx/rotate.sh\n    sleep %d\ndone\n"

// RenderInstaller builds the one-file POSIX sh installer of the rules of p: it detects OpenWrt (fw4, uci, cron)
// or a plain nftables host (systemd units, cron when there is no systemd), checks that the client listen
// port is free, and installs, refreshes and rotates the rules. It never changes the port.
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
	var w strings.Builder
	w.WriteString(installerHead)
	fmt.Fprintf(&w, "PORT='%d'\nTABLE='%s'\nROTATE='%s'\nREFRESH='%s'\n", p.ClientListen, p.table(), yesNo(p.Pick == "interval"), yesNo(p.FetchURL != ""))
	fmt.Fprintf(&w, "REPLY='%s'\nSRC='%s'\nSPORT='%d'\nFAMILY='%s'\n", yesNo(p.Lane != addrpool.LaneHop), p.canonical(), p.ServerPort, map[bool]string{true: "ipv6", false: "ipv4"}[p.V6])
	base, announce := poolURLs(p)
	fmt.Fprintf(&w, "BASE='%s'\nPOOLURL='%s'\nPOOLMODE='%s'\nPOOLFIXED='%s'\nexport BASE POOLURL\n", base, announce, poolDefaultMode(p), poolFixedList(p))
	w.WriteString(installerLib)
	heredoc(&w, "put \"$DIR/spray.nft.new\" 644", ow.Nft)
	w.WriteString("\n}\n\n")
	w.WriteString("files_openwrt() {\n")
	for _, f := range ow.Files {
		if f.Path != "/etc/lucx/spray.nft" {
			putFile(&w, f)
		}
	}
	w.WriteString(":\n}\n\nfiles_linux() {\n")
	for _, f := range lx.Files {
		if f.Path != "/etc/lucx/spray.nft" && !strings.HasPrefix(f.Path, "/etc/systemd/") {
			putFile(&w, f)
		}
	}
	putFile(&w, File{Path: "/etc/lucx/fw.sh", Content: fwScript(p), Exec: true})
	w.WriteString("    if [ \"$HAS_SYSTEMD\" = yes ]; then\n")
	for _, f := range lx.Files {
		if strings.HasPrefix(f.Path, "/etc/systemd/") {
			putFileIn(&w, f, "        ")
		}
	}
	putFileIn(&w, File{Path: "/etc/systemd/system/lucx-spray-load.service", Content: fmt.Sprintf(bootUnit, p.table())}, "        ")
	w.WriteString("    else\n")
	putFileIn(&w, File{Path: "/etc/lucx/rotate-loop.sh", Content: fmt.Sprintf(rotateLoop, p.IntervalSec, p.IntervalSec), Exec: true}, "        ")
	w.WriteString("    fi\n}\n\n")
	w.WriteString(installerTail)
	return w.String(), nil
}

// fwScript re-applies the iptables accept for the untracked replies at boot; it does nothing unless the installer chose iptables.
func fwScript(p Params) string {
	bin := map[bool]string{true: "ip6tables", false: "iptables"}[p.V6]
	dport := ""
	if p.ClientListen > 0 {
		dport = fmt.Sprintf(" --dport %d", p.ClientListen)
	}
	rule := fmt.Sprintf(`-s %s -p udp --sport %d%s -m comment --comment lucx-spray-installer -j ACCEPT`, p.canonical(), p.ServerPort, dport)
	return fmt.Sprintf(`#!/bin/sh
# lucx-ui: accept the untracked spray replies in the host iptables INPUT chain (ufw and firewalld are handled by the installer).
[ "$(cat /etc/lucx/spray.fw 2>/dev/null)" = iptables ] || exit 0
command -v %[1]s >/dev/null 2>&1 || exit 0
if [ "$1" = remove ]; then
    while %[1]s -w 5 -D INPUT %[2]s 2>/dev/null; do :; done
    exit 0
fi
%[1]s -w 5 -C INPUT %[2]s 2>/dev/null || %[1]s -w 5 -I INPUT 1 %[2]s
`, bin, rule)
}

// poolURLs is the rules URL without the client pool and the announcement URL next to it.
func poolURLs(p Params) (base, announce string) {
	base = laneBaseURL(p.FetchURL)
	if base == "" {
		return "", ""
	}
	return base, strings.Replace(base, "/spray.nft", "/spray-pool", 1)
}

// poolDefaultMode is the client pool mode embedded in the installer: fixed when the panel
// already resolved one for this subscription, off otherwise.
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

// poolScript detects the client address pool on every refetch (ubus on OpenWrt, the IPv6
// addresses of the default route interface elsewhere), builds the lane query and announces
// the pool to the server. The mode lives in /etc/lucx/spray.pool, written by the installer.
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

// heredoc writes cmd with body as a quoted here-document; the delimiter is chosen so no line of body equals it.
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

const installerHead = `#!/bin/sh
# lucx-ui router rules installer, generated for one subscription. Do not edit.
#   install or update:  curl -fsSL '<this URL>' | sh
#   remove:             curl -fsSL '<this URL>' | sh -s -- --uninstall
#   client pool:        ... | sh -s -- --client-pool auto|<prefix>[,<prefix>]|off
#   diagnostics:        ... | sh -s -- --diag
# It never changes the client listen port: if the port is taken, change it in the panel.
`

const installerLib = `
ROOT="${LUCX_ROOT:-}"
DIR="$ROOT/etc/lucx"
MODE=install
case "$POOLMODE" in fixed) POOLARG="$POOLFIXED" ;; *) POOLARG="$POOLMODE" ;; esac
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

# write_pool stores the chosen client pool mode: auto, fixed prefixes, or off.
write_pool() {
    case "$POOLARG" in
        off | '') pm=off; pf='' ;;
        auto) pm=auto; pf='' ;;
        *) pm=fixed; pf=$POOLARG ;;
    esac
    printf "LUCX_POOLMODE='%s'\nLUCX_POOLFIXED='%s'\n" "$pm" "$pf" > "$DIR/spray.pool"
}

# put FILE MODE < content: write next to the target and rename, so a reader never sees half a file.
put() {
    mkdir -p "$(dirname "$1")" || die "cannot create $(dirname "$1")"
    cat > "$1.tmp" || die "cannot write $1"
    chmod "$2" "$1.tmp" && mv "$1.tmp" "$1" || die "cannot install $1"
}

detect() {
    OS=linux
    [ -f "$ROOT/etc/openwrt_release" ] && OS=openwrt
    HAS_SYSTEMD=no
    if [ "$OS" = linux ] && have systemctl && [ -d "$ROOT/run/systemd/system" ]; then
        HAS_SYSTEMD=yes
    fi
}

need_root() {
    [ -n "$ROOT" ] || [ "$(id -u)" = 0 ] || die "run this as root (for example: curl ... | sudo sh)"
}

# sockets lists the listening UDP sockets; ss first, netstat on busybox.
sockets() {
    if have ss; then ss "$1" 2>/dev/null; else netstat "$1" 2>/dev/null; fi
}

check_port() {
    [ -n "$PORT" ] && [ "$PORT" != 0 ] || return 0
    if ! have ss && ! have netstat; then
        say "lucx: warning: neither ss nor netstat is installed, UDP port $PORT was not checked"
        return 0
    fi
    # A re-run finds the port held by the tunnel it was installed for.
    if [ -f "$DIR/spray.port" ] && [ "$(cat "$DIR/spray.port")" = "$PORT" ]; then
        return 0
    fi
    sockets -lun | awk -v p="$PORT" '{ n = split($4, a, ":"); if (a[n] == p) f = 1 } END { exit !f }' || return 0
    # A kernel WireGuard/AmneziaWG socket has no owning process in ss, so ask the tunnel tools first.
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

cron_drop() {
    have crontab || return 0
    crontab -l 2>/dev/null | grep -v '# lucx-spray' | crontab - 2>/dev/null
    return 0
}

cron_add() {
    have crontab || return 1
    { crontab -l 2>/dev/null | grep -v '# lucx-spray'; for l in "$@"; do printf '%s # lucx-spray\n' "$l"; done; } | crontab -
}

# udp_to is the destination-port part of the reply rule: empty when the client has no fixed listen port.
udp_to() {
    if [ -n "$PORT" ] && [ "$PORT" != 0 ]; then printf ' port %s' "$PORT"; fi
}

# fw_open lets the untracked replies (source: the lane server port) through a host firewall that drops
# everything but established traffic; ufw and firewalld keep the rule themselves, iptables gets fw.sh.
fw_open() {
    FW=none
    [ "$REPLY" = yes ] || return 0
    if have ufw && ufw status 2>/dev/null | grep -qi '^Status: active'; then
        # shellcheck disable=SC2046
        ufw allow in proto udp from "$SRC" port "$SPORT" to any$(udp_to) comment lucx-spray >/dev/null 2>&1 || say "lucx: warning: ufw refused the rule for the replies from $SRC port $SPORT"
        FW=ufw
    elif have firewall-cmd && firewall-cmd --state >/dev/null 2>&1; then
        rich=$(fw_rich)
        firewall-cmd --permanent --add-rich-rule="$rich" >/dev/null 2>&1 || say "lucx: warning: firewalld refused the rule for the replies from $SRC"
        firewall-cmd --add-rich-rule="$rich" >/dev/null 2>&1
        FW=firewalld
    elif have iptables || have ip6tables; then
        FW=iptables
    fi
    printf '%s\n' "$FW" > "$DIR/spray.fw"
    if [ "$FW" = iptables ] && [ -z "$ROOT" ]; then
        "$DIR/fw.sh" || say "lucx: warning: iptables refused the rule for the replies from $SRC port $SPORT"
    fi
}

# fw_rich is the firewalld rich rule: it cannot match the source port, so it accepts the pool address on the listen port.
fw_rich() {
    fam=ipv4
    [ "$FAMILY" = ipv6 ] && fam=ipv6
    if [ -n "$PORT" ] && [ "$PORT" != 0 ]; then
        printf 'rule family="%s" source address="%s" port port="%s" protocol="udp" accept' "$fam" "$SRC" "$PORT"
    else
        printf 'rule family="%s" source address="%s" protocol value="udp" accept' "$fam" "$SRC"
    fi
}

fw_close() {
    [ "$REPLY" = yes ] || return 0
    if have ufw; then
        # shellcheck disable=SC2046
        ufw delete allow in proto udp from "$SRC" port "$SPORT" to any$(udp_to) >/dev/null 2>&1
    fi
    if have firewall-cmd; then
        rich=$(fw_rich)
        firewall-cmd --permanent --remove-rich-rule="$rich" >/dev/null 2>&1
        firewall-cmd --remove-rich-rule="$rich" >/dev/null 2>&1
    fi
    [ -x "$DIR/fw.sh" ] && "$DIR/fw.sh" remove
    rm -f "$DIR/spray.fw"
    return 0
}

files_common() {
    `

const installerTail = `
install_openwrt() {
    have uci || die "uci not found: this does not look like OpenWrt"
    files_openwrt
    sh "$DIR/uci.sh"
    [ "$(uci -q get firewall.lucx_spray_inc.path)" = /etc/lucx/spray.nft ] || die "the firewall include was not created, see the output above"
    if [ "$ROTATE" = yes ]; then
        "$ROOT/etc/init.d/lucx-spray" enable
        "$ROOT/etc/init.d/lucx-spray" restart
    fi
}

install_linux() {
    files_linux
    fw_open
    nft -f "$DIR/spray.nft" || die "nft could not load the rules"
    if [ "$HAS_SYSTEMD" = yes ]; then
        systemctl daemon-reload
        systemctl enable lucx-spray-load.service >/dev/null 2>&1
        [ "$REFRESH" = yes ] && systemctl enable --now lucx-spray.timer >/dev/null 2>&1
        [ "$ROTATE" = yes ] && systemctl enable --now lucx-rotate.timer >/dev/null 2>&1
        return 0
    fi
    set -- "@reboot nft -f /etc/lucx/spray.nft"
    [ "$FW" = iptables ] && set -- "$@" "@reboot /etc/lucx/fw.sh"
    [ "$REFRESH" = yes ] && set -- "$@" "*/10 * * * * /etc/lucx/refresh.sh"
    [ "$ROTATE" = yes ] && set -- "$@" "@reboot nohup /etc/lucx/rotate-loop.sh >/dev/null 2>&1"
    if cron_add "$@"; then
        :
    else
        say "lucx: warning: neither systemd nor cron found, the rules are loaded now but will not survive a reboot"
    fi
    if [ "$ROTATE" = yes ]; then
        pkill -f rotate-loop.sh 2>/dev/null
        nohup "$DIR/rotate-loop.sh" >/dev/null 2>&1 &
    fi
}

do_install() {
    detect
    need_root
    have nft || die "nft not found: install nftables"
    if [ "$REFRESH" != yes ] && [ "$POOLARG" != off ] && [ "$POOLARG" != '' ]; then
        say "lucx: warning: the rules have no fetch URL, so the client pool needs a manual update; set a rules URL in the panel"
    fi
    check_port
    mkdir -p "$DIR" || die "cannot create $DIR"
    write_pool
    files_common
    out=$(nft -c -f "$DIR/spray.nft.new" 2>&1) || { rm -f "$DIR/spray.nft.new"; die "nft rejects the rules: $out"; }
    mv "$DIR/spray.nft.new" "$DIR/spray.nft" || die "cannot install $DIR/spray.nft"
    if [ "$OS" = openwrt ]; then install_openwrt; else install_linux; fi
    printf '%s\n' "$PORT" > "$DIR/spray.port"
    # With a client pool the first rules must already carry it: refetch them now, keep the embedded ones on failure.
    if [ "$REFRESH" = yes ] && [ -x "$DIR/refresh.sh" ]; then
        "$DIR/refresh.sh" || say "lucx: warning: could not refetch the rules with the client pool; the rules without it are loaded"
    fi
    say "lucx: rules installed ($OS). The path is picked by the rules, the tunnel itself stays untouched."
    if [ "$POOLARG" != off ] && [ "$POOLARG" != '' ]; then
        say "lucx: client address pool mode: $POOLARG (change it by re-running with --client-pool)"
    fi
    if [ -n "$PORT" ] && [ "$PORT" != 0 ]; then
        say "lucx: your AWG client must use ListenPort = $PORT (the exported client config already has it)."
    fi
}

do_uninstall() {
    detect
    need_root
    if have uci; then
        uci -q delete firewall.lucx_spray_inc
        uci -q delete firewall.lucx_spray
        uci commit firewall
        [ -x /etc/init.d/firewall ] && /etc/init.d/firewall reload
    fi
    if [ -x "$ROOT/etc/init.d/lucx-spray" ]; then
        "$ROOT/etc/init.d/lucx-spray" disable
        "$ROOT/etc/init.d/lucx-spray" stop
    fi
    if have systemctl; then
        for u in lucx-spray.timer lucx-rotate.timer lucx-spray-load.service lucx-spray.service lucx-rotate.service; do
            systemctl disable --now "$u" >/dev/null 2>&1
        done
    fi
    pkill -f rotate-loop.sh 2>/dev/null
    fw_close
    cron_drop
    if have nft; then nft delete table inet "$TABLE" 2>/dev/null; fi
    rm -f "$ROOT/etc/init.d/lucx-spray" "$ROOT"/etc/systemd/system/lucx-spray.service "$ROOT"/etc/systemd/system/lucx-spray.timer \
        "$ROOT"/etc/systemd/system/lucx-rotate.service "$ROOT"/etc/systemd/system/lucx-rotate.timer "$ROOT"/etc/systemd/system/lucx-spray-load.service
    have systemctl && systemctl daemon-reload >/dev/null 2>&1
    rm -f "$DIR/spray.nft" "$DIR/spray.nft.new" "$DIR/uci.sh" "$DIR/refresh.sh" "$DIR/rotate.sh" "$DIR/rotate-loop.sh" "$DIR/spray.port" "$DIR/fw.sh" "$DIR/spray.fw" "$DIR/spray.pool" "$DIR/pool.sh"
    rmdir "$DIR" 2>/dev/null
    say "lucx: rules removed."
}

# do_diag prints the same counters as the panel: per-stage packets, and the number of
# distinct server and client endpoints seen in the dynamic sets of the last ten minutes.
do_diag() {
    need_root
    have nft || die "nft not found"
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
    say "columns: seen_req = requests to server addresses and ports, seen_rep = replies from server addresses to client ports"
}

case "$MODE" in
    install) do_install ;;
    uninstall) do_uninstall ;;
    diag) do_diag ;;
    *) say "usage: curl -fsSL URL | sh [-s -- [--uninstall] [--client-pool auto|PREFIXES|off] [--diag]]"; exit 0 ;;
esac
`
