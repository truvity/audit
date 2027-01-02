// How the components tell the front page from another page with a hero (Starlight's 404 has one).
export const FRONT = 'family-front';
export const isFront = (route) => route.entry.data.hero?.title === FRONT;
