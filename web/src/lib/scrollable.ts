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
  function observeContents() {
    observer.disconnect();
    observer.observe(node);
    for (const child of node.children) observer.observe(child);
    update();
  }
  // A filtered board or a late issue lookup can replace the entire contents
  // without changing the viewport's own dimensions.
  const children = new MutationObserver(observeContents);
  children.observe(node, { childList: true });
  observeContents();
  return () => {
    children.disconnect();
    observer.disconnect();
  };
}
