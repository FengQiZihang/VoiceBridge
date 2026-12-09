#!/bin/sh
set -eu
version=${1:?Usage: deploy.sh VERSION}
case "$version" in *[!a-zA-Z0-9._-]*|'') echo 'Invalid version' >&2; exit 1;; esac
root=/opt/voicebridge
release="$root/releases/$version"
test -x "$release/voicebridge-relay-linux-amd64"
test -f "$release/voicebridge.service"
test -f "$release/nginx-location.conf"
test -f /home/web/conf.d/proj56-public-ip.conf
mkdir -p "$root/backups"
if test -L "$root/current"; then readlink "$root/current" > "$root/backups/previous-release"; fi
backup="$root/backups/proj56-public-ip.conf.$version"
if ! test -f "$backup"; then cp -p /home/web/conf.d/proj56-public-ip.conf "$backup"; fi
install -m 644 "$release/voicebridge.service" /etc/systemd/system/voicebridge.service
ln -sfn "$release" "$root/current"
systemctl daemon-reload
systemctl enable voicebridge.service
systemctl restart voicebridge.service
for n in 1 2 3 4 5; do
    if curl -fsS http://127.0.0.1:18765/api/health 2>/dev/null; then break; fi
    sleep 1
done
curl -fsS http://127.0.0.1:18765/api/health > /dev/null
python3 - "$release/nginx-location.conf" <<'PY'
from pathlib import Path
import sys
config = Path('/home/web/conf.d/proj56-public-ip.conf')
text = config.read_text()
if 'location /voicebridge/' not in text:
    anchor = '    location / {'
    if text.count(anchor) != 1:
        raise SystemExit('Expected exactly one existing root location; left unchanged')
    addition = Path(sys.argv[1]).read_text()
    addition = '\n'.join('    ' + line if line else '' for line in addition.splitlines())
    config.write_text(text.replace(anchor, addition + '\n\n' + anchor, 1))
PY
if ! docker exec nginx nginx -t; then
    cp -p "$backup" /home/web/conf.d/proj56-public-ip.conf
    echo 'Nginx validation failed; original configuration restored' >&2
    exit 1
fi
docker exec nginx nginx -s reload
curl --retry 3 --retry-delay 1 --retry-all-errors -fsS -H 'Host: 43.133.233.235' http://127.0.0.1/voicebridge/api/health
systemctl is-active voicebridge.service
