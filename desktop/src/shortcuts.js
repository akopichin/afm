const ALT_ACTIONS = { KeyA: 'assistant', KeyL: 'live' };
const PRIMARY_ACTIONS = { KeyH: 'home', KeyJ: 'next', KeyK: 'previous', KeyM: 'model', KeyD: 'changes' };
const SHIFT_ACTIONS = { KeyK: 'picker', KeyC: 'connect-run' };

// Option is matched by physical key (it changes the typed char on Mac); Control-K stays an editing key on Mac.
export function shortcutAction(input, platform = process.platform) {
  if (input.type !== 'keyDown' || input.isAutoRepeat || input.isComposing) return null;
  if (input.alt && !input.control && !input.meta) {
    if (input.shift) return input.code === 'KeyA' ? 'move-assistant' : null;
    return ALT_ACTIONS[input.code] ?? null;
  }
  const primary = platform === 'darwin' ? input.meta && !input.control : input.control && !input.meta;
  if (!primary || input.alt) return null;
  const key = String(input.key).toLowerCase();
  if (input.shift) return key === 'enter' ? 'launch' : SHIFT_ACTIONS[input.code] ?? null;
  if (key === ',') return 'settings';
  if (/^[1-9]$/.test(key)) return Number(key);
  return PRIMARY_ACTIONS[input.code] ?? null;
}

// These stay Desktop's even when the AFM page has focus.
export function dashboardShortcutMessage(input, platform = process.platform) {
  const action = shortcutAction(input, platform);
  if (action === 'picker') return 'switch-project';
  if (action !== null && action !== 'launch') return { navigate: action };
  return null;
}
