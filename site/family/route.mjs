// The page that is not there keeps the menu and leads back to the start.
import { defineRouteMiddleware } from '@astrojs/starlight/route-data';

export const onRequest = defineRouteMiddleware((context) => {
  const route = context.locals.starlightRoute;
  if (route.id !== '404' && route.entry.slug !== '404') return;
  route.hasSidebar = true;
  const start = import.meta.env.BASE_URL.replace(/\/?$/, '/');
  if (route.entry.data.hero) route.entry.data.hero.actions = [{ text: 'Go to the start page', link: start, variant: 'primary' }];
});
