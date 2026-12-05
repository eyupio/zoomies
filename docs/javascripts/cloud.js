/* The home page's fork reads fine without this script. With it, the divider
   between the two doors becomes a separator a reader can drag or move with the
   arrow keys, so they can weigh one door against the other. */
(() => {
  document.querySelectorAll('[data-fork]').forEach((fork) => {
    const axis = fork.querySelector('.fork-axis');
    if (!axis) return;
    // Past these the installer command no longer fits its half of the page.
    const min = 42;
    const max = 62;
    let split = parseFloat(fork.style.getPropertyValue('--split')) || 46;
    axis.removeAttribute('aria-hidden');
    axis.setAttribute('role', 'separator');
    axis.setAttribute('aria-orientation', 'vertical');
    axis.setAttribute('aria-label', 'Balance between Self-hosted and Zoomies Cloud. Drag, or use the arrow keys.');
    axis.setAttribute('aria-valuemin', String(min));
    axis.setAttribute('aria-valuemax', String(max));
    axis.tabIndex = 0;
    fork.classList.add('live');
    const announce = () => {
      const self = Math.round(split);
      axis.setAttribute('aria-valuenow', String(self));
      axis.setAttribute('aria-valuetext', `Self-hosted ${self} percent, Cloud ${100 - self} percent`);
    };
    const set = (next) => {
      split = Math.min(max, Math.max(min, next));
      fork.style.setProperty('--split', String(split));
      announce();
    };
    announce();
    let dragging = false;
    axis.addEventListener('pointerdown', (event) => {
      dragging = true;
      axis.setPointerCapture(event.pointerId);
      fork.classList.add('dragging');
      axis.focus();
      event.preventDefault();
    });
    axis.addEventListener('pointermove', (event) => {
      if (!dragging) return;
      const box = fork.getBoundingClientRect();
      set(((event.clientX - box.left) / box.width) * 100);
    });
    // Letting go of the divider hands the chores over again; the chips are
    // already Us underneath, so a browser that cannot replay them loses nothing.
    const stop = () => {
      if (!dragging) return;
      dragging = false;
      fork.classList.remove('dragging');
      // Only the handover: a button mid-hover has an animation of its own.
      (fork.getAnimations?.({ subtree: true }) ?? [])
        .filter((a) => a.animationName === 'handover')
        .forEach((a) => {
          a.cancel();
          a.play();
        });
    };
    axis.addEventListener('pointerup', stop);
    axis.addEventListener('pointercancel', stop);
    axis.addEventListener('keydown', (event) => {
      const step = event.shiftKey ? 10 : 2;
      if (event.key === 'ArrowLeft') set(split - step);
      else if (event.key === 'ArrowRight') set(split + step);
      else if (event.key === 'Home') set(min);
      else if (event.key === 'End') set(max);
      else return;
      event.preventDefault();
    });
  });
})();
