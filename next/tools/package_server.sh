#!/bin/sh
# Build the Linux x86-64 server bundle and a docker load archive without running amd64 tools.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
out=${1:-"$root/../builds/aqua-54321"}
mkdir -p "$out"
out=$(cd "$out" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
name=next-server-linux-amd64
app="$tmp/$name"
mkdir -p "$app/settings" "$app/world"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$root/src/server" build \
    -trimpath -buildvcs=false -mod=readonly -ldflags="-s -w" -o "$app/next-server" ./cmd/next-server
cp "$root/.next-root" "$app/"
cp -R "$root/settings/dataspec_next" "$app/settings/"
cp "$root/settings/terrain3d/royalia.json" "$app/settings/"
# nxstore.Open initializes the SQLite file. Never copy a player's database or repeat -init.
printf 'next\n' > "$app/world/next.root"
cat > "$app/Dockerfile" <<'EOF'
FROM scratch
WORKDIR /game
COPY .next-root next-server ./
COPY settings/ ./settings/
COPY --chown=65532:65532 world/ ./world/
USER 65532:65532
EXPOSE 54321/tcp
ENTRYPOINT ["/game/next-server"]
CMD ["-listen","0.0.0.0:54321","-store","sqlite","-savedb","world","-terrain3d","settings/royalia.json"]
EOF
tar -C "$tmp" -czf "$out/$name.tar.gz" "$name"
docker buildx build --platform linux/amd64 --tag yggdrasil/next-server:amd64-54321 \
    --output "type=docker,dest=$out/$name.docker.tar" "$app"
