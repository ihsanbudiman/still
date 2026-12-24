/**
 * Browsers match `:focus-visible` when a script returns focus from a text field, even
 * after a mouse click. Every overlay therefore asks how it was closed before it moves
 * focus, and `app.css` hides the keyboard outline while the pointer is in use.
 */
export type Modality = 'keyboard' | 'pointer';

const navigation = /^(Tab|Escape|Enter|Home|End|Arrow(Up|Down|Left|Right)|Page(Up|Down))$/;
const modifiers = new Set(['Alt', 'AltGraph', 'CapsLock', 'Control', 'Fn', 'Meta', 'Shift']);
const editors =
  'textarea,[contenteditable]:not([contenteditable="false"]),input:not([type="checkbox"],[type="radio"],[type="button"],[type="color"],[type="file"],[type="range"])';

/** Whether a key press means that the keyboard is moving through the interface. */
export function navigates(
  event: Pick<KeyboardEvent, 'key' | 'isComposing' | 'altKey' | 'ctrlKey' | 'metaKey'>,
  editing: boolean
) {
  if (
    event.isComposing ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    modifiers.has(event.key)
  )
    return false;
  // Typing in a field that was clicked is not keyboard navigation.
  return !editing || navigation.test(event.key);
}

let modality: Modality = 'keyboard';
let pointerTime = -Infinity;

function use(next: Modality) {
  if (next === modality) return;
  modality = next;
  document.documentElement.dataset.modality = next;
}

if (typeof document !== 'undefined') {
  const options = { capture: true, passive: true };
  const point = (event: Event) => {
    pointerTime = event.timeStamp;
    use('pointer');
  };
  window.addEventListener('pointerdown', point, options);
  window.addEventListener('pointerup', point, options);
  window.addEventListener(
    'keydown',
    (event) => {
      const editing = event.target instanceof Element && !!event.target.closest(editors);
      if (navigates(event, editing)) use('keyboard');
    },
    options
  );
  window.addEventListener(
    'click',
    (event) => {
      // Screen readers click without pointer or key events. A label's click also has no
      // detail, but it always follows the pointer that pressed it.
      if (event.isTrusted && !event.detail && event.timeStamp - pointerTime > 1000) use('keyboard');
    },
    options
  );
}

export function inputModality() {
  return modality;
}

/**
 * Return focus to the control that opened an overlay.
 * Keyboard users always return to the trigger with a visible ring. Pointer users keep
 * focus on the trigger (without a ring, hidden by `app.css`) after choosing an item inside
 * the overlay so dialog shortcuts and Tab work naturally, and leave focus alone when
 * dismissing by clicking outside.
 */
export function restoreFocus(trigger?: HTMLElement | null, outside = false) {
  if (!trigger?.isConnected) return;
  if (modality === 'keyboard') {
    trigger.focus({ preventScroll: true });
    return;
  }
  if (outside) return;
  // Anything else that is focused was chosen by the user or by the next overlay.
  const active = document.activeElement;
  if (active && active !== document.body && !active.closest('.ds-popover')) return;
  trigger.focus({ preventScroll: true });
}

/** `onCloseAutoFocus` for every Bits UI popover and menu. */
export function returnFocus(event: Event, trigger?: HTMLElement | null, outside = false) {
  event.preventDefault();
  restoreFocus(trigger, outside);
}
