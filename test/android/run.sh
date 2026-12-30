#!/usr/bin/env bash
# Uses the app on a running emulator like a person: two accounts, two networks with
# the same addresses. APK must be built with -PsitkaInsecure.
set -euo pipefail
APK=$(realpath "$1")
SHOTS=$(realpath -m "${2:-.cache/android}"); mkdir -p "$SHOTS"
cd "$(dirname "$0")/../e2e"
NODES="proxy coordinator api-public api-internal api-admin bob carol site"
adb shell settings put global hide_error_dialogs 1
. ./lib.sh
SERVER=http://172.31.250.10 # the emulator reaches it through this computer
APP=com.usesitka.app
trap 'code=$?; [ $code = 0 ] || { shot failed; adb logcat -d -b crash | tail -n 40; adb logcat -d -s GoLog sitka ReactNativeJS ReactNative ActivityManager:W | tail -n 80; screen | tail -n 60; sitka bob status; }; (exit $code); finish' EXIT

shot() { adb exec-out screencap -p > "$SHOTS/$1.png" || true; }
# Right after a start the emulator is slow, and Android complains about its own apps.
screen() {
  local all x y rest; all=$(elements)
  if grep -q "isn't responding" <<<"$all"; then
    if grep -q "Sitka isn't responding" <<<"$all"; then echo "Sitka hangs" >&2; exit 1; fi
    read -r x y rest <<<"$(grep '| Wait$' <<<"$all")"
    adb shell input tap "$x" "$y"
    return
  fi
  echo "$all"
}
# What is on the screen: a line for each element with its text and centre.
elements() {
  adb shell uiautomator dump /sdcard/ui.xml >/dev/null 2>&1 && adb exec-out cat /sdcard/ui.xml | python3 -c '
import re, sys, xml.etree.ElementTree as E
for n in E.parse(sys.stdin).iter("node"):
    a = n.attrib
    x1, y1, x2, y2 = map(int, re.findall(r"-?\d+", a["bounds"]))
    if a["text"] or a["content-desc"]:
        print((x1 + x2) // 2, (y1 + y2) // 2, a["checked"], a["content-desc"] or "-", "|", a["text"])'
}
shows() { screen | has -F "$1"; }
tap() { # text [number of the match, otherwise the last one]
  retry shows "$1"
  local x y rest; read -r x y rest <<<"$(screen | grep -F "$1" | sed -n "${2:-\$}p")"
  adb shell input tap "$x" "$y"
}
back_to_app() { adb shell am start -n $APP/org.sitka.mobile.MainActivity >/dev/null; }

step "install"
adb install -r "$APK" >/dev/null
adb shell settings put global device_name phone
adb shell am start -n $APP/org.sitka.mobile.MainActivity >/dev/null
retry shows "Welcome to Sitka"
shot welcome

sign_in() { # email
  tap "Server |"
  adb shell input text "$SERVER"
  adb shell input keyevent KEYCODE_ESCAPE # hides the keyboard
  tap "Sign in with a browser"
  sleep 3; back_to_app
  retry shows "Continue in the browser"
  local jar code; code=$(screen | grep -o 'code=[A-Z-]*' | head -n 1 | cut -d= -f2)
  [ -n "$code" ] || die "no code on the screen"
  curl -fsS "$SERVER/v1/device/$code/approve" -H 'content-type: application/json' -d "{\"email\":\"$1\",\"password\":\"$PASS\"}" >/dev/null
  retry shows "Accounts"
}
step "two accounts"
sign_in alice@home.example
swipe() { adb shell input swipe 500 1500 500 300 200; sleep 1; }
swipe; tap "Add account"
sign_in alice@work.example

step "both networks at once"
for n in bob carol; do
  email=$n@example.com; login $n $email; sitka $n up office
  on $n sh -c 'mkdir -p /www && hostname > /www/name && dd if=/dev/urandom of=/www/big bs=1M count=20 2>/dev/null && httpd -h /www'
done
adb shell input swipe 500 300 500 1500 200; sleep 1
tap "Connect to first / office"
retry shows "Sitka needs a VPN" # the app explains itself before Android asks
shot disclosure
tap "Not now"; retry shows "Accounts"
adb shell ip addr | has 'inet 10.7.0.2' && die "connected without consent"
tap "Connect to first / office"; tap "Agree and continue"
# Android asks once whether the app may create a VPN.
for _ in $(seq 20); do screen | has -iE '\| (OK|Allow)$' && break; sleep 1; done
shot question
read -r x y rest <<<"$(screen | grep -iE '\| (OK|Allow)$' | tail -n 1)"; adb shell input tap "$x" "$y"
sleep 2
tap "Connect to second / office"
ping_from_phone() { adb shell ping -c1 -W2 "$1" | has ' 0% packet loss'; }
retry ping_from_phone 10.7.0.1
retry ping_from_phone 198.19.0.1
shot connected

step "every address leads to the right device"
fetch() { adb shell "printf 'GET /$2 HTTP/1.0\r\n\r\n' | nc -w 5 $1 80" | tr -d '\r' | tail -n 1; }
[ "$(fetch 10.7.0.1 name)" = bob ] || die "10.7.0.1 is $(fetch 10.7.0.1 name), not bob"
[ "$(fetch 198.19.0.1 name)" = carol ] || die "198.19.0.1 is $(fetch 198.19.0.1 name), not carol"
sum() { adb shell "printf 'GET /big HTTP/1.0\r\n\r\n' | nc -w 20 $1 80 | tail -c 20971520 | sha256sum" | cut -d' ' -f1; }
for pair in bob:10.7.0.1 carol:198.19.0.1; do
  [ "$(sum "${pair#*:}")" = "$(on "${pair%:*}" sha256sum /www/big | cut -d' ' -f1)" ] || die "data from ${pair%:*} is corrupted"
  echo "20 MB from ${pair%:*} done at ${SECONDS}s"
done
on carol ping -c1 -W5 10.7.0.2 >/dev/null || die "carol cannot reach the phone"
sitka bob status | grep alice; sitka carol status | grep alice

step "names, and the internet next to them"
retry ping_from_phone bob-bob.office.first.sitka
retry ping_from_phone carol-carol.office.second.sitka
for name in github.com example.com wikipedia.org; do
  got=$(adb shell ping -c1 -W1 $name 2>&1 || true) # GitHub lets no ping through, the name is enough
  has "^PING $name (" <<<"$got" || die "names of the internet do not work: $got"
done

step "the networks return after the app was killed"
adb shell am force-stop $APP; sleep 1
if ping_from_phone 10.7.0.1; then die "still connected without the app"; fi
back_to_app
retry ping_from_phone 10.7.0.1
retry ping_from_phone 198.19.0.1

step "internet through bob"
api PUT "/organizations/$ORG1/nodes/$(api GET "/organizations/$ORG1/nodes" | jq -r '.[] | select(.name == "bob") | .id')/exit" '{"exit":true}' >/dev/null
sitka bob share office internet
retry shows " devices"; tap " devices" 1 # of the first network
retry shows "Through bob"; tap "Through bob"
through_bob() { adb shell ping -c1 -W2 203.0.113.10 | has ' 0% packet loss'; }
retry shows "Internet traffic goes through bob"
shot exit
retry through_bob

step "disconnect"
tap "Connect to first / office"; sleep 1; tap "Connect to second / office"
gone() { ! adb shell ip addr | has 'inet 10.7.0.2'; }
retry gone
step "PASS"
