// Give keyboard users a tab stop only while the region needs scrolling.
export function focusWhenScrollable(node: HTMLElement) {
  const update = () => {
    if (node.scrollHeight > node.clientHeight || node.scrollWidth > node.clientWidth) {
      node.tabIndex = 0;
    } else {
      node.removeAttribute('tabindex');
    }
  };
  const observer = new ResizeObserver(update);
  observer.observe(node);
  for (const child of node.children) observer.observe(child);
  update();
  return () => observer.disconnect();
}
