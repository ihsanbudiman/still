import type { Attachment } from 'svelte/attachments';

type Line = { left: number; top: number; bottom: number };

/** Show a manual popover beside a line of text: below it, or above when that has more room. */
export function floatAt(line: () => Line | undefined): Attachment<HTMLElement> {
  return (element) => {
    const gap = 6;
    const margin = 8;
    const view = window.visualViewport;
    let up = false;

    function place() {
      const at = line();
      // An on-screen keyboard shrinks the visual viewport but not the window.
      const start = view?.offsetTop ?? 0;
      const end = start + (view?.height ?? window.innerHeight);
      const visible = !!at && at.bottom > start && at.top < end;
      element.style.visibility = visible ? '' : 'hidden';
      if (!at || !visible) return;
      element.style.maxHeight = '';
      const height = element.offsetHeight;
      const below = end - at.bottom - gap - margin;
      const above = at.top - start - gap - margin;
      // Filtering shrinks the list. Keep its side while it fits, so it does not jump over the line.
      up = up ? height <= above || above > below : height > below && above > below;
      const room = Math.max(0, up ? above : below);
      if (height > room) element.style.maxHeight = room + 'px';
      const right = document.documentElement.clientWidth - element.offsetWidth - margin;
      element.style.left = Math.max(margin, Math.min(at.left, right)) + 'px';
      element.style.top = (up ? at.top - gap - Math.min(height, room) : at.bottom + gap) + 'px';
    }
    function scrolled(event: Event) {
      if (event.target !== element) place();
    }

    if (!element.matches(':popover-open')) element.showPopover();
    place();
    // Filtering changes the height, which matters when the list sits above the line.
    const resized = new ResizeObserver(place);
    resized.observe(element);
    window.addEventListener('scroll', scrolled, true);
    window.addEventListener('resize', place);
    view?.addEventListener('resize', place);
    view?.addEventListener('scroll', place);
    return () => {
      resized.disconnect();
      window.removeEventListener('scroll', scrolled, true);
      window.removeEventListener('resize', place);
      view?.removeEventListener('resize', place);
      view?.removeEventListener('scroll', place);
    };
  };
}
