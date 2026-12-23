import Theme from '@openlinkos/vitepress-theme';
import HomeChain from './home/HomeChain.vue';
import HomeConnect from './home/HomeConnect.vue';
import HomeNight from './home/HomeNight.vue';
import HomePart from './home/HomePart.vue';
import HomeReplay from './home/HomeReplay.vue';
import HomeShot from './home/HomeShot.vue';
import HomeStart from './home/HomeStart.vue';
import SiteLayout from './SiteLayout.vue';
import './docs.css';

// What the home page is made of (home/), registered for its Markdown. The spread keeps the theme's own enhanceApp
// (its interface pieces) working.
const components = { HomeChain, HomeConnect, HomeNight, HomePart, HomeReplay, HomeShot, HomeStart };

export default {
  ...Theme,
  Layout: SiteLayout,
  enhanceApp(ctx) {
    for (const [name, component] of Object.entries(components)) {
      ctx.app.component(name, component);
    }
    Theme.enhanceApp?.(ctx);
  },
};
