// The signs of the family: one grid (24 x 24), one corner, one weight. All are drawn in currentColor.
// session: two sides, one dot on the empty side. audit: a log, each entry on the next.
// quota: a fill that stops at a limit. atoom: a ring (its own sign is its own; this only holds its place).
export const signs = {
  session:
    '<rect x="1.5" y="1.5" width="21" height="21" rx="4" fill="none" stroke="currentColor" stroke-width="3"/>' +
    '<path d="M12 0h8a4 4 0 0 1 4 4v16a4 4 0 0 1-4 4h-8z" fill="currentColor"/>' +
    '<circle cx="7" cy="12" r="2.6" fill="currentColor"/>',
  audit:
    '<rect x="0" y="1" width="16" height="6" rx="2" fill="currentColor"/>' +
    '<rect x="4" y="9" width="16" height="6" rx="2" fill="currentColor"/>' +
    '<rect x="8" y="17" width="16" height="6" rx="2" fill="currentColor"/>',
  quota:
    '<rect x="0" y="0" width="24" height="4" rx="2" fill="currentColor"/>' +
    '<rect x="1.5" y="8" width="21" height="14.5" rx="4" fill="none" stroke="currentColor" stroke-width="3"/>' +
    '<rect x="3" y="14" width="18" height="8" rx="2" fill="currentColor"/>',
  atoom: '<circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="3"/>',
};

/** The sign as a file, for the tab: one colour for each scheme. */
export const signSvg = (sign, light, dark) =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" color="${light}">` +
  `<style>@media (prefers-color-scheme:dark){svg{color:${dark}}}</style>${signs[sign]}</svg>\n`;
