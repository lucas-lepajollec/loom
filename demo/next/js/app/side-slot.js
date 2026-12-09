// Emplacement du panneau latéral qu'une page peut occuper (l'arbre de
// Fichiers, par exemple). La page garde son état ; seul l'affichage part
// dans la barre latérale.
import { render, useLayoutEffect, createStore } from '../core/lib.js';

export const sideSlot = createStore({ owner: '' });
export const SLOT_ID = 'side-slot';

export function SidePortal({ owner, children }) {
  useLayoutEffect(() => {
    sideSlot.set({ owner });
    return () => {
      const el = document.getElementById(SLOT_ID);
      if (el) render(null, el);
      if (sideSlot.get().owner === owner) sideSlot.set({ owner: '' });
    };
  }, [owner]);
  useLayoutEffect(() => {
    const el = document.getElementById(SLOT_ID);
    if (el) render(children, el);
  });
  return null;
}
