// An unread dialog has no request identity; if open at observation start, its first identity is seeded silently.
export const stageKey = item => [item.runKey, item.stageId, item.kind].join('|');

export const unconfirmedKeys = items => new Set(items.filter(item => !item.requestAt).map(stageKey));

// A stage that got an identity or went away stops being special.
export const stillUnconfirmed = (keys, items) => {
  const current = unconfirmedKeys(items);
  return new Set([...keys].filter(key => current.has(key)));
};
