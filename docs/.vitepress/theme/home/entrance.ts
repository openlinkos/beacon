// The entrance of what lies further down the page: each thing given here waits a little below its place and comes to
// it when it is seen, those seen together a beat apart (home.css has the times); a picture settles from lying back. What is on screen when the page
// starts, or above it, never waits; nor does anything with reduced motion or without JavaScript.
import { onBeforeUnmount, onMounted } from 'vue';

export const useEntrance = (things: () => Iterable<Element>): void => {
  let watching: IntersectionObserver | undefined;
  onMounted(() => {
    if (!('IntersectionObserver' in window) || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const arrive = (thing: Element, nth: number): void => {
      const el = thing as HTMLElement;
      el.style.setProperty('--nth', String(nth));
      el.classList.replace('enter-wait', 'enter-go');
      const rest = (event: TransitionEvent): void => {
        if (event.target !== el || event.propertyName !== 'transform') return;
        el.removeEventListener('transitionend', rest);
        el.classList.remove('enter-go', 'enter-lift');
        el.style.removeProperty('--nth');
      };
      el.addEventListener('transitionend', rest);
    };
    watching = new IntersectionObserver(
      (seen) => {
        let nth = 0;
        for (const entry of seen) {
          if (!entry.isIntersecting) continue;
          watching?.unobserve(entry.target);
          arrive(entry.target, nth++);
        }
      },
      { rootMargin: '0px 0px -8% 0px' },
    );
    for (const thing of things()) {
      if (thing.getBoundingClientRect().top < innerHeight) continue;
      thing.classList.add('enter-wait');
      if (thing.matches('figure, .lifts')) thing.classList.add('enter-lift');
      watching.observe(thing);
    }
  });
  onBeforeUnmount(() => watching?.disconnect());
};
