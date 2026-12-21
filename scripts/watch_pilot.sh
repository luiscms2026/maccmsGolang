#!/usr/bin/env bash
set -u
root=$1
unit=maccmsgo-module-pilot
while true; do
  if systemctl --user is-active --quiet "$unit"; then sleep 30; continue; fi
  if [[ -f "$HOME/.local/state/maccmsgo/pause" ]]; then exit 0; fi
  recent=$(journalctl --user -u "$unit" -n 40 --no-pager 2>/dev/null | grep -E 'too many integration/review attempts|PILOT_COMPLETE' | tail -n 1 || true)
  if [[ "$recent" == *PILOT_COMPLETE* ]]; then exit 0; fi
  if [[ "$recent" != *'too many integration/review attempts'* ]]; then sleep 30; continue; fi
  systemctl --user reset-failed "$unit" 2>/dev/null || true
  systemd-run --user --unit="$unit" --working-directory="$root/worktrees/integration" --setenv="PATH=$PATH" --property=KillMode=control-group --property=UMask=0077 --property=TimeoutStopSec=45 --property=MemoryMax=3G /usr/bin/python3 -Bu "$root/worktrees-automation/modules/scripts/pilot.py" "$root" >/dev/null
  sleep 30
done
