#!/usr/bin/env bash
set -euo pipefail

MIERU_SRC="${1:-}"
if [[ -z "$MIERU_SRC" ]]; then
  echo "usage: patch.sh /path/to/mieru-src" >&2
  exit 1
fi
if [[ ! -f "${MIERU_SRC}/pkg/socks5/handler.go" ]]; then
  echo "invalid mieru source path: ${MIERU_SRC}" >&2
  exit 1
fi

cp "$(dirname "$0")/v2mieru_event.gotmpl" "${MIERU_SRC}/pkg/socks5/v2mieru_event.go"
cp "$(dirname "$0")/v2mieru_ratelimit.gotmpl" "${MIERU_SRC}/pkg/socks5/v2mieru_ratelimit.go"
cp "$(dirname "$0")/v2mieru_ratelimit_test.gotmpl" "${MIERU_SRC}/pkg/socks5/v2mieru_ratelimit_test.go"

python3 - "$MIERU_SRC" <<'PY'
from pathlib import Path
import sys

root = Path(sys.argv[1])
socks5 = root / "pkg/socks5/socks5.go"
handler = root / "pkg/socks5/handler.go"

text = socks5.read_text()
old = '''\tctx := context.Background()
\trequest, err := s.readRequest(proxyConn)
'''
new = '''\tctx := context.Background()
\trequest, err := s.readRequest(proxyConn)
'''
if old not in text:
    raise SystemExit("socks5.go request anchor not found")
text = text.replace(old, new, 1)

old = '''\tif userName == "" {
\t\tlog.Debugf("Failed to determine user name from the connection")
\t} else {
\t\tlog.Debugf("User %q initiated the connection", userName)
\t\tegressInput.Env = map[string]string{
\t\t\t"user": userName,
\t\t}
\t}
'''
new = '''\tif userName == "" {
\t\tlog.Debugf("Failed to determine user name from the connection")
\t} else {
\t\tlog.Debugf("User %q initiated the connection", userName)
\t\tegressInput.Env = map[string]string{
\t\t\t"user": userName,
\t\t}
\t}
\tctx = withV2mieruTunnelEvent(ctx, newV2mieruTunnelEvent(userName, proxyConn, request.DstAddr))
\tproxyConn = wrapV2mieruRateLimitedConn(userName, proxyConn)
'''
if old not in text:
    raise SystemExit("socks5.go user context anchor not found")
text = text.replace(old, new, 1)
socks5.write_text(text)

text = handler.read_text()
old = '''\tdefer target.Close()

\t// Send success.
\tlocal := target.LocalAddr().(*net.TCPAddr)
'''
new = '''\tdefer target.Close()
\topenEvent := emitV2mieruOpen(ctx, target.RemoteAddr().String())

\t// Send success.
\tlocal := target.LocalAddr().(*net.TCPAddr)
'''
if old not in text:
    raise SystemExit("handler.go open event anchor not found")
text = text.replace(old, new, 1)

old = '''\treturn common.BidiCopy(proxyConn, target)
'''
new = '''\tupload, download, copyErr := v2mieruBidiCopy(proxyConn, target)
\temitV2mieruClose(openEvent, upload, download)
\treturn copyErr
'''
if old not in text:
    raise SystemExit("handler.go bidi copy anchor not found")
text = text.replace(old, new, 1)
handler.write_text(text)
PY
