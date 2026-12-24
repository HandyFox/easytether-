#!/bin/bash
# End-to-end test on Linux, as root. A "computer" that has no internet of its own reaches a
# "website" through the phone's real networking code. Usage: test-link.sh reflecttether simulator-classes
set -eu
BIN=$(readlink -f "$1"); SIM=$(readlink -f "$2"); T=$(mktemp -d); PIDS=()
cleanup() { for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done; sleep 1; for n in rtpc rtphone rtweb; do ip netns del $n 2>/dev/null || true; done; rm -rf "$T" /etc/netns/rtpc; }
trap cleanup EXIT
for n in rtpc rtphone rtweb; do ip netns add $n; ip -n $n link set lo up; done
# computer 192.168.49.10 -- 192.168.49.1 phone 203.0.113.1 -- 203.0.113.10 website
ip link add rtw0 netns rtpc type veth peer name p2p0 netns rtphone
ip link add cell0 netns rtphone type veth peer name eth0 netns rtweb
ip -n rtpc addr add 192.168.49.10/24 dev rtw0; ip -n rtpc link set rtw0 up
ip -n rtphone addr add 192.168.49.1/24 dev p2p0; ip -n rtphone link set p2p0 up
ip -n rtphone addr add 203.0.113.1/24 dev cell0; ip -n rtphone link set cell0 up
ip -n rtweb addr add 203.0.113.10/24 dev eth0; ip -n rtweb link set eth0 up
ip netns exec rtphone sysctl -qw net.ipv4.ip_forward=0
mkdir -p "$T/www" /etc/netns/rtpc; echo hello-from-the-internet > "$T/www/index.html"; head -c 150000000 /dev/urandom > "$T/www/big"
echo nameserver 192.0.2.1 > /etc/netns/rtpc/resolv.conf
ip netns exec rtweb python3 -m http.server 80 -d "$T/www" >/dev/null 2>&1 & PIDS+=($!)
ip netns exec rtweb dnsmasq -k --no-resolv --no-hosts --address=/site.test/203.0.113.10 --listen-address=203.0.113.10 --bind-interfaces >/dev/null 2>&1 & PIDS+=($!)
ip netns exec rtweb python3 -c '
import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(("",9999))
while 1:
    d,a=s.recvfrom(65535); s.sendto(d,a)' & PIDS+=($!)
ip netns exec rtphone java -cp "$SIM" PhoneSimulator 192.168.49.1 203.0.113.10 & PIDS+=($!)
sleep 2
PC="ip netns exec rtpc"
if $PC curl -s -m 3 http://203.0.113.10/ >/dev/null; then echo "FAIL: computer already had internet"; exit 1; fi
$PC "$BIN" link 192.168.49.1:8228 & PIDS+=($!); APP=$!
for i in $(seq 40); do $PC ip link show reflect0 >/dev/null 2>&1 && break; sleep .25; done; sleep 2
ok() { echo "PASS: $1"; }
[ "$($PC curl -s -m 10 http://203.0.113.10/)" = hello-from-the-internet ]; ok "web page"
[ "$($PC dig +short +time=5 @198.18.0.2 site.test)" = 203.0.113.10 ]; ok "DNS over UDP"
[ "$($PC dig +tcp +short +time=5 @198.18.0.2 site.test)" = 203.0.113.10 ]; ok "DNS over TCP"
[ "$($PC curl -s -m 10 -x http://192.168.49.1:8228 http://203.0.113.10/)" = hello-from-the-internet ]; ok "manual HTTP proxy, without the computer app"
$PC python3 - <<'P'
import socket,os
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(5)
for n in (1,500,1400,4000):
    d=os.urandom(n); s.sendto(d,("203.0.113.10",9999)); assert s.recvfrom(65535)[0]==d
P
ok "UDP, small and fragmented"
$PC curl -s -m 60 -o "$T/got" -w 'speed %{speed_download} bytes/s\n' http://203.0.113.10/big; cmp "$T/got" "$T/www/big"; ok "150 MB download, byte for byte"
$PC bash -c 'for i in $(seq 200); do curl -s -m 20 http://203.0.113.10/ & done; wait' | grep -c hello | grep -qx 200; ok "200 connections at once"
r=0; $PC curl -s -m 10 http://203.0.113.10:81/ || r=$?; [ $r = 7 ]; ok "closed port is refused at once"
kill $APP; for i in $(seq 20); do kill -0 $APP 2>/dev/null || break; sleep .5; done
! $PC ip link show reflect0 >/dev/null 2>&1; ok "adapter removed on exit"
