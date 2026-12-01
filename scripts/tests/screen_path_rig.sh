#!/usr/bin/env bash
# screen_path_rig.sh OUT [LAN_AT_S] [ONE_WAY_MS] — Screen's path choice against a real Chrome viewer, unprivileged.
#
# A made network of network namespaces in a user namespace (no root): the computer and the phone on a LAN of their
# own (a veth between them), every other path between them far (through a router, ONE_WAY_MS per hop each way:
# 150 ms gives the 600 ms round trips of the owner's VPN, 11-29), the relay's TURN behind the router. The LAN drops
# everything until LAN_AT_S seconds after Chrome starts (never, with "never"). The computer's side is the screencast
# session (daemon/screencast/pathrig_test.go, tag pathrig); the viewer is Chrome's headless shell (libwebrtc, as the
# phone's WebView) on a page that answers as Screen's does and reports its selected pair and frames.
#
# OUT gets computer.log (one RIG line per quarter second of what Chrome says, and the session's trace), turn.log,
# chrome.log. OUT must be a fresh directory. PATHRIG_SHAPE picks the computer's way out (see below), PATHRIG_SECONDS
# the view's length, PATHRIG_CHROME_FLAGS extra Chrome flags (its ICE log: --enable-logging=stderr
# --vmodule=p2p_transport_channel=1,connection=1). The relay: PATHRIG_TURN=relay runs Mewla's own TURN
# (daemon/relay, its peer rules and credentials) instead of a plain Pion one; PATHRIG_TURN_PERMIT=public has the plain
# one refuse private peers; PATHRIG_RELAYS=N gives the computer N relay candidates (the owner's Mac had 4);
# PATHRIG_TURN_TCP=1 has it reach Mewla's relay over TCP (as behind a proxy's TUN); PATHRIG_WAIT_PERMISSIONS=1 has its
# TURN client wait for each permission, as before 12-01. Mewla's relay holds each allocation to 8000 kbit/s and tells
# the computer so, as production's does; PATHRIG_RELAY_KBPS=0 tells it nothing (the encoder may then go over what
# the relay passes). PATHRIG_TCP_TRACE=1 logs every TCP connection to the relay (ss: window, queues, retransmits) four
# times a second into tcp.log, and the computer's writes to it ("RIG tcpw": how many, how slow).
# PATHRIG_SQUEEZE=FROM-TO:KBIT narrows the way to the phone for a while (seconds after Chrome starts). The
# computer also logs a stats line a second (pair, frames, rate, round trip, ice_wait), Chrome's video counters
# (received, dropped, lost, resends and key frames asked, freezes) and, at the end, how late the page's
# stamped key events (one each 100 ms, as taps) arrived: "RIG taps n= p50= p90= max=".
set -euo pipefail

if [ "${1:-}" = inner ]; then
  shift
  out=$1 lan_at=$2 oneway=$3 chrome=$4 seconds=$5
  # This shell's namespace is the internet: the relay (1.2.3.4) and the far route between the two homes' routers.
  ip link set lo up
  ip addr add 1.2.3.4/32 dev lo
  unshare -n sleep 900 & C=$!   # the computer
  unshare -n sleep 900 & NC=$!  # the computer's home router (NAT)
  unshare -n sleep 900 & P=$!   # the phone
  unshare -n sleep 900 & NP=$!  # the phone's way out (its VPN's exit, NAT)
  sleep 0.3
  ns() { local pid=$1; shift; nsenter -t "$pid" -n "$@"; }
  ip link add c-lan type veth peer name p-lan; ip link set c-lan netns "$C"; ip link set p-lan netns "$P"
  ip link add c-up type veth peer name nc-in; ip link set c-up netns "$C"; ip link set nc-in netns "$NC"
  ip link add p-up type veth peer name np-in; ip link set p-up netns "$P"; ip link set np-in netns "$NP"
  ip link add r-nc type veth peer name nc-out; ip link set nc-out netns "$NC"
  ip link add r-np type veth peer name np-out; ip link set np-out netns "$NP"
  ip addr add 7.7.7.1/24 dev r-nc; ip addr add 8.8.8.1/24 dev r-np
  ip link set r-nc up; ip link set r-np up
  echo 1 > /proc/sys/net/ipv4/ip_forward
  ns "$C" sh -c 'ip link set lo up; ip addr add 192.168.1.2/24 dev c-lan; ip addr add 10.0.1.2/24 dev c-up; ip link set c-lan up; ip link set c-up up; ip route add default via 10.0.1.1'
  ns "$P" sh -c 'ip link set lo up; ip addr add 192.168.1.3/24 dev p-lan; ip addr add 10.0.2.2/24 dev p-up; ip link set p-lan up; ip link set p-up up; ip route add default via 10.0.2.1'
  for pair in "$NC 10.0.1.1 7.7.7.2 7.7.7.1 nc" "$NP 10.0.2.1 8.8.8.2 8.8.8.1 np"; do
    set -- $pair
    ns "$1" sh -c "ip link set lo up; ip addr add $2/24 dev $5-in; ip addr add $3/24 dev $5-out; ip link set $5-in up; ip link set $5-out up; ip route add default via $4; echo 1 > /proc/sys/net/ipv4/ip_forward"
    ns "$1" nft add table ip nat
    ns "$1" nft add chain ip nat post '{ type nat hook postrouting priority 100; }'
    ns "$1" nft add rule ip nat post oifname "$5-out" masquerade
  done
  # The computer's way out (PATHRIG_SHAPE): nat, a home router's NAT; public-host, the computer also holds a public
  # address of its own (routed to it, no NAT); split-exit, mihomo's: the relay's STUN/TURN port (3478) leaves from
  # one address and everything else (checks to the phone) from another, a proxy node's.
  case "${PATHRIG_SHAPE:-nat}" in
    nat) ;;
    public-host)
      ns "$C" ip addr add 7.7.7.3/32 dev c-up
      ns "$NC" sh -c 'ip route add 7.7.7.3/32 via 10.0.1.2; echo 1 > /proc/sys/net/ipv4/conf/nc-out/proxy_arp'
      ns "$NC" nft flush chain ip nat post
      ns "$NC" nft add rule ip nat post oifname nc-out ip saddr 10.0.1.0/24 masquerade ;;
    split-exit)
      ns "$NC" ip addr add 7.7.7.9/24 dev nc-out
      ns "$NC" nft flush chain ip nat post
      ns "$NC" nft add rule ip nat post oifname nc-out ip daddr 1.2.3.4 udp dport 3478 snat to 7.7.7.2
      ns "$NC" nft add rule ip nat post oifname nc-out snat to 7.7.7.9 ;;
    owner)
      # The owner's 11-30: the phone's exit (a VPN's) is a 1:1 NAT that takes unsolicited packets, and the computer
      # gets no server-reflexive address (its STUN check is lost, as behind mihomo's fake-IP DNS); its TURN works.
      ns "$NP" nft flush chain ip nat post
      ns "$NP" nft add rule ip nat post oifname np-out snat to 8.8.8.2
      ns "$NP" nft add chain ip nat pre '{ type nat hook prerouting priority -100; }'
      ns "$NP" nft add rule ip nat pre iifname np-out ip daddr 8.8.8.2 dnat to 10.0.2.2
      ns "$NC" nft add table inet stun
      ns "$NC" nft add chain inet stun forward_in '{ type filter hook forward priority 0; }'
      ns "$NC" nft add rule inet stun forward_in iifname nc-in udp dport 3478 @th,64,16 0x0001 drop ;;
    *) echo "unknown PATHRIG_SHAPE" >&2; exit 2 ;;
  esac
  echo "shape ${PATHRIG_SHAPE:-nat}" >> "$out/rig.log"
  # Far: each crossing of the internet, each way.
  tc qdisc add dev r-nc root netem delay "${oneway}ms"
  tc qdisc add dev r-np root netem delay "${oneway}ms"
  if [ -n "${PATHRIG_FAR_EXTRA_MS:-}" ]; then
    # The phone's exit is far from the computer (a VPN's): what goes straight between the two homes takes
    # PATHRIG_FAR_EXTRA_MS more each way, toward the phone at most PATHRIG_FAR_KBIT behind a 1 s queue; what goes
    # through the relay does not (the owner's 11-30 view: direct 1.7 s and 1 fps, the relay's pairs 0.6-0.8 s).
    for side in "$NC nc-out 8.8.8.0/24 ${PATHRIG_FAR_KBIT:-600}kbit" "$NP np-out 7.7.7.0/24 100mbit"; do
      set -- $side
      ns "$1" tc qdisc add dev "$2" root handle 1: prio bands 3 priomap 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
      ns "$1" tc qdisc add dev "$2" parent 1:1 handle 10: netem delay "${oneway}ms" limit 10000
      ns "$1" tc qdisc add dev "$2" parent 1:2 handle 20: tbf rate "$4" burst 16kb latency 1000ms
      ns "$1" tc qdisc add dev "$2" parent 20:1 handle 21: netem delay "$((oneway + PATHRIG_FAR_EXTRA_MS))ms" loss "${PATHRIG_FAR_LOSS:-0}%" limit 10000
      ns "$1" tc filter add dev "$2" parent 1: protocol ip prio 1 u32 match ip dst "$3" flowid 1:2
    done
  else
    ns "$NC" tc qdisc add dev nc-out root netem delay "${oneway}ms"
    ns "$NP" tc qdisc add dev np-out root netem delay "${oneway}ms"
  fi
  # The LAN carries the page (TCP) at once, and the picture's path (UDP) only from LAN_AT.
  for pid in "$C" "$P"; do
    ns "$pid" nft add table inet lan
    ns "$pid" nft add chain inet lan out '{ type filter hook output priority 0; }'
    ns "$pid" nft add rule inet lan out oifname '{ "c-lan", "p-lan" }' meta l4proto udp drop
    # PATHRIG_LAN_TCP=closed: the LAN takes no TCP either but the page's (a VPN that takes all LAN traffic but the app's).
    if [ "${PATHRIG_LAN_TCP:-open}" = closed ]; then
      ns "$pid" nft add rule inet lan out oifname '{ "c-lan", "p-lan" }' tcp dport != 8800 tcp sport != 8800 drop
    fi
  done
  export PATHRIG_TURN_ADDR=1.2.3.4:3478 PATHRIG_HTTP_ADDR=192.168.1.2:8800 PATHRIG_SECONDS=$seconds
  "$out/rig.test" -test.run '^TestPathRigTURN$' -test.v > "$out/turn.log" 2>&1 &
  TURN=$!
  ns "$C" "$out/rig.test" -test.run '^TestPathRigComputer$' -test.v > "$out/computer.log" 2>&1 &
  COMPUTER=$!
  for _ in $(seq 100); do grep -q '^RIG listening' "$out/computer.log" 2>/dev/null && break; sleep 0.2; done
  mkdir -p "$out/home"
  echo "probe $(ns "$P" curl -sS -m 8 -o /dev/null -w '%{http_code} %{time_total}s' http://192.168.1.2:8800/ 2>&1)" >> "$out/rig.log"
  ns "$P" env HOME="$out/home" "$chrome" --no-sandbox --headless --disable-gpu --user-data-dir="$out/profile" \
    --autoplay-policy=no-user-gesture-required ${PATHRIG_CHROME_FLAGS:-} http://192.168.1.2:8800/ > "$out/chrome.log" 2>&1 &
  CHROME=$!
  echo "chrome started $(date +%T.%N)" >> "$out/rig.log"
  if [ "${PATHRIG_TCP_TRACE:-}" = 1 ]; then
    # Every TCP connection to the relay, both ends (the relay here, the computer, the phone), four times a second.
    ( t0=$(date +%s%N); while kill -0 "$CHROME" 2>/dev/null; do
        t=$(( ($(date +%s%N) - t0) / 1000000 ))
        for side in "relay ." "computer $C" "phone $P"; do
          set -- $side
          if [ "$2" = . ]; then ss -tinmH 'sport = :3478' 2>/dev/null; else ns "$2" ss -tinmH 'dport = :3478' 2>/dev/null; fi | paste - - | sed "s/^/$t $1 /"
        done
        sleep 0.25
      done ) > "$out/tcp.log" 2>&1 &
  fi
  if [ -n "${PATHRIG_SQUEEZE:-}" ]; then
    # PATHRIG_SQUEEZE=FROM-TO:KBIT: from FROM to TO seconds after Chrome starts, the internet carries at most KBIT
    # toward the phone's exit (whatever path the picture takes), behind a 300 ms queue; then as before.
    ( span=${PATHRIG_SQUEEZE%%:*} kbit=${PATHRIG_SQUEEZE##*:}
      sleep "${span%%-*}"
      tc qdisc change dev r-np root netem delay "${oneway}ms" rate "${kbit}kbit" limit $((kbit * 1000 / 8 * 3 / 10 / 1200 + 2))
      echo "squeeze ${kbit}kbit $(date +%T.%N)" >> "$out/rig.log"
      sleep "$(echo "${span#*-} - ${span%%-*}" | bc)"
      tc qdisc change dev r-np root netem delay "${oneway}ms" limit 10000
      echo "squeeze lifted $(date +%T.%N)" >> "$out/rig.log" ) &
  fi
  if [ "$lan_at" != never ]; then
    sleep "$lan_at"
    ns "$C" nft delete table inet lan
    ns "$P" nft delete table inet lan
    echo "lan open $(date +%T.%N)" >> "$out/rig.log"
  fi
  wait "$COMPUTER" || true
  kill "$CHROME" "$TURN" "$C" "$NC" "$P" "$NP" 2>/dev/null || true
  wait 2>/dev/null || true
  exit 0
fi

out=${1:?usage: screen_path_rig.sh OUT [LAN_AT_S|never] [ONE_WAY_MS]}
lan_at=${2:-6}
oneway=${3:-150}
seconds=${PATHRIG_SECONDS:-30}
root=$(cd "$(dirname "$0")/../.." && pwd)
[ -d "$out" ] && [ -z "$(ls -A "$out")" ] || { echo "OUT must be an empty directory" >&2; exit 2; }
chrome=${CHROME:-$(ls -d "$HOME"/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell 2>/dev/null | tail -1)}
[ -x "$chrome" ] || { echo "no Chrome headless shell (set CHROME)" >&2; exit 2; }
(cd "$root/daemon" && go test -c -tags pathrig -o "$out/rig.test" ./screencast)
unshare -rn --kill-child bash "$0" inner "$out" "$lan_at" "$oneway" "$chrome" "$seconds"
grep -E '^RIG' "$out/computer.log" | grep -v ' chrome ' || true
