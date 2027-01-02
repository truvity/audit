// What the projects of the family share and what each is: the name, the one sentence, the sign and the colours.
// audit and quota copy this folder unchanged; a change is made in the repository that holds the model, then copied.
// A colour set has: side (the large fields), onSide (words on them), accent (the same colour as words and links on the
// page) and tint (a quiet background). Contrast of every pair is checked by scripts/check-browser.mjs on the built pages.
export const family = {
  session: {
    name: 'session',
    sentence: 'Sign-in for the websites behind your gateway.',
    sign: 'session',
    url: 'https://truvity.github.io/session/',
    colours: {
      light: { side: '#b4135a', onSide: '#ffffff', accent: '#a40f50', tint: '#fbe8f0' },
      dark: { side: '#a01150', onSide: '#ffffff', accent: '#ff8cb8', tint: '#3a1a2a' },
    },
  },
  audit: {
    name: 'audit',
    sentence: 'Writes down after the action what happened and what was used.',
    sign: 'audit',
    url: null, // https://truvity.github.io/audit/ when that site is published
    colours: {
      light: { side: '#1d45ad', onSide: '#ffffff', accent: '#1d45ad', tint: '#e8eefc' },
      dark: { side: '#1a3a94', onSide: '#ffffff', accent: '#9db4ff', tint: '#1b2342' },
    },
  },
  quota: {
    name: 'quota',
    sentence: 'Asks before the action whether this customer may still do it.',
    sign: 'quota',
    url: null, // https://truvity.github.io/quota/ when that site is published
    colours: {
      light: { side: '#f2b400', onSide: '#17141a', accent: '#7c5300', tint: '#fdf0cc' },
      dark: { side: '#e0a800', onSide: '#17141a', accent: '#f2c14e', tint: '#362a08' },
    },
  },
  atoom: {
    name: 'atoom',
    sentence: 'A public library of building blocks for keys, encryption and storage.',
    sign: 'atoom',
    url: 'https://atoom.id',
    colours: null,
  },
};
