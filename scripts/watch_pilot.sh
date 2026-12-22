#!/usr/bin/env bash
set -u
root=$1
unit=maccmsgo-module-pilot
while true; do
  if systemctl --user is-active --quiet "$unit"; then sleep 30; continue; fi
  if [[ -f "$HOME/.local/state/maccmsgo/pause" ]]; then exit 0; fi
  recent=$(journalctl --user -u "$unit" -n 40 --no-pager 2>/dev/null | grep -E 'too many integration/review attempts|PILOT_COMPLETE' | tail -n 1 || true)
  if [[ "$recent" == *PILOT_COMPLETE* ]]; then
    if /usr/bin/python3 -c "import json,sys; s=json.load(open('$HOME/.local/state/maccmsgo/pilot-state.json')); sys.exit(0 if all(s.get('modules',{}).get(m,{}).get('status')=='accepted' for m in ['PB01','MOD01','ART01','ROLE01','PB02','TOPIC01','WEBSITE01','LIVE01','PB03','PB04','MANGA01','PLOT01','PB05','PB06']) else 1)"; then exit 0; fi
  elif [[ "$recent" != *'too many integration/review attempts'* ]]; then sleep 30; continue; fi
  systemctl --user reset-failed "$unit" 2>/dev/null || true
  systemd-run --user --unit="$unit" --working-directory="$root/worktrees/integration" --setenv="PATH=$PATH" --property=KillMode=control-group --property=UMask=0077 --property=TimeoutStopSec=45 --property=MemoryMax=3G /usr/bin/python3 -Bu "$root/worktrees-automation/modules/scripts/pilot.py" "$root" >/dev/null
  sleep 30
done
