// Défilement d'un fil, partagé par les sessions d'agent et les discussions.
// - Collé en bas : le fil suit ce qui s'écrit, y compris un bloc qui grandit
//   ou une image qui se charge, pas seulement un nouveau message.
// - Décollé : un redimensionnement (panneau latéral, terminal, fenêtre) garde
//   le même message au même endroit au lieu de faire remonter le fil.
// - Le composeur flotte au-dessus du bas du fil : sa hauteur devient
//   --cv-dock et réserve la place sous le dernier message.
import { useEffect, useRef } from '../../core/lib.js';

const NEAR_END = 80;

export function atEnd(el) {
  return el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_END;
}

// Premier enfant du contenu encore visible, et son écart au haut de la vue.
function anchorOf(box) {
  const content = box.firstElementChild;
  if (!content) return null;
  const top = box.scrollTop;
  for (const el of content.children) {
    const bottom = el.offsetTop + el.offsetHeight;
    if (bottom > top) return { el, offset: el.offsetTop - top };
  }
  return null;
}

// scroller : ref du conteneur qui défile ; stick : ref booléenne partagée
// avec le composant (il la remet à vrai quand il veut revenir en bas).
export function useThreadScroll(scroller, stick, deps = []) {
  const anchor = useRef(null);
  const settling = useRef(0);
  useEffect(() => {
    const box = scroller.current;
    if (!box) return undefined;
    let frame = 0;
    const toEnd = () => { box.scrollTop = box.scrollHeight; };
    const settle = () => {
      // Le navigateur borne scrollTop pendant un redimensionnement et émet un
      // scroll : on ne le prend pas pour un geste de l'utilisateur.
      settling.current = performance.now();
      if (stick.current) { toEnd(); return; }
      const a = anchor.current;
      if (a?.el?.isConnected) box.scrollTop = a.el.offsetTop - a.offset;
    };
    const onScroll = () => {
      if (performance.now() - settling.current < 120) {
        if (stick.current) toEnd();
        return;
      }
      stick.current = atEnd(box);
      if (!frame) frame = requestAnimationFrame(() => { frame = 0; anchor.current = anchorOf(box); });
    };
    // Une intention de remonter décolle tout de suite, avant même le scroll.
    const onIntent = e => { if (e.deltaY < 0) stick.current = false; };
    const sizes = new ResizeObserver(settle);
    sizes.observe(box);
    const watchContent = () => { if (box.firstElementChild) sizes.observe(box.firstElementChild); };
    watchContent();
    const children = new MutationObserver(watchContent);
    children.observe(box, { childList: true });
    box.addEventListener('scroll', onScroll, { passive: true });
    box.addEventListener('wheel', onIntent, { passive: true });
    anchor.current = anchorOf(box);
    return () => {
      sizes.disconnect(); children.disconnect();
      box.removeEventListener('scroll', onScroll);
      box.removeEventListener('wheel', onIntent);
      if (frame) cancelAnimationFrame(frame);
    };
  }, [scroller.current, ...deps]);
}

// Hauteur du composeur posé sur le bas du fil, en variable CSS sur host.
export function useDockHeight(host, selector = '.composer-wrap') {
  useEffect(() => {
    const root = host.current;
    const dock = root?.querySelector(selector);
    if (!root || !dock) return undefined;
    const apply = () => root.style.setProperty('--cv-dock', Math.ceil(dock.getBoundingClientRect().height) + 'px');
    const sizes = new ResizeObserver(apply);
    sizes.observe(dock);
    apply();
    return () => sizes.disconnect();
  }, [host.current]);
}
