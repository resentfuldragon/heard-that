#!/bin/sh
# Adds Heard That to your app menu, for your user only. Run with --remove to undo.
# Your transcripts stay either way, in ~/.local/share/heard-that.
set -e
cd "$(dirname "$0")"
data="${XDG_DATA_HOME:-$HOME/.local/share}"
app="$HOME/.local/lib/heard-that"
bin="$HOME/.local/bin/heard-that"
icon="$data/icons/hicolor/scalable/apps/heard-that.svg"
menu="$data/applications/heard-that.desktop"
if [ "$1" = "--remove" ]; then
  rm -f "$bin" "$icon" "$menu"
  rm -rf "$app"
  echo "Heard That has been removed. What it heard is still in $data/heard-that; delete that folder too if you don't want it."
  exit 0
fi
mkdir -p "$(dirname "$bin")" "$(dirname "$icon")" "$(dirname "$menu")" "$(dirname "$app")"
rm -rf "$app.new"
mkdir -p "$app.new"
cp -R heard-that engine LICENSE THIRD-PARTY-LICENSES.txt "$app.new/"
rm -rf "$app"
mv "$app.new" "$app"
ln -sf "$app/heard-that" "$bin"
install -m 644 icon.svg "$icon"
cat > "$menu" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Heard That
Comment=Search what was said in your videos and recordings
Exec="$app/heard-that"
Icon=heard-that
Categories=AudioVideo;Audio;Utility;
StartupWMClass=heard-that
DESKTOP
echo "Done. Heard That is in your app menu."
