/* The home page's fork reads fine without this script: the controller sits in
   the Cloud dock and the ledger says who does what there. With it, the
   controller can be carried to either dock (drag it, press it, or use the arrow
   keys), the ledger hands three chores over, and the four machines below are
   wired to wherever it lands, because that is the whole claim: the controller
   moves, the machines do not. */
(() => {
  const NS = 'http://www.w3.org/2000/svg';
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  const copy = {
    self: { where: 'Run by you', status: 'Controller on your network: you upgrade it, check its backups and recover it.' },
    cloud: { where: 'Hosted by us', status: 'Controller on Zoomies Cloud: we upgrade it, check its backups and recover it.' },
  };

  document.querySelectorAll('[data-fork]').forEach((stage) => {
    const ctrl = stage.querySelector('.ctrl');
    const docks = { self: stage.querySelector('[data-dock="self"]'), cloud: stage.querySelector('[data-dock="cloud"]') };
    const svg = stage.querySelector('.wires');
    const machines = [...stage.querySelectorAll('.machines > li')];
    const status = stage.querySelector('[data-fork-status]');
    if (!ctrl || !docks.self || !docks.cloud || !svg) return;

    stage.append(ctrl);
    stage.classList.add('live');
    let side = stage.dataset.side === 'self' ? 'self' : 'cloud';
    // Where the controller is drawn, relative to the stage, and where it is going.
    let pos = { x: 0, y: 0 };
    let goal = { x: 0, y: 0 };
    let vel = { x: 0, y: 0 };
    let raf = 0;

    const dockAt = (name) => {
      const s = stage.getBoundingClientRect();
      const d = docks[name].getBoundingClientRect();
      return { x: d.left - s.left, y: d.top - s.top, w: d.width };
    };

    const wires = machines.map(() => {
      const path = document.createElementNS(NS, 'path');
      const dot = document.createElementNS(NS, 'circle');
      dot.setAttribute('r', '2.5');
      svg.append(path, dot);
      return { path, dot };
    });

    const draw = () => {
      ctrl.style.transform = `translate(${pos.x}px, ${pos.y}px)`;
      if (getComputedStyle(svg).display === 'none') return;
      const s = stage.getBoundingClientRect();
      const cx = pos.x + ctrl.offsetWidth / 2;
      const cy = pos.y + ctrl.offsetHeight;
      machines.forEach((m, i) => {
        const r = m.getBoundingClientRect();
        const mx = r.left - s.left + r.width / 2;
        const my = r.top - s.top;
        const mid = (my + cy) / 2;
        wires[i].path.setAttribute('d', `M${mx} ${my}C${mx} ${mid} ${cx} ${mid} ${cx} ${cy}`);
      });
    };

    // A light spring: it settles in about a third of a second and overshoots a
    // little, so the controller lands in its dock rather than stopping dead.
    const step = () => {
      const k = 0.16;
      const damp = 0.68;
      vel = { x: (vel.x + (goal.x - pos.x) * k) * damp, y: (vel.y + (goal.y - pos.y) * k) * damp };
      pos = { x: pos.x + vel.x, y: pos.y + vel.y };
      const resting = Math.hypot(goal.x - pos.x, goal.y - pos.y) < 0.3 && Math.hypot(vel.x, vel.y) < 0.3;
      if (resting) pos = { ...goal };
      draw();
      raf = resting ? 0 : requestAnimationFrame(step);
    };
    const glide = () => {
      if (reduced.matches) {
        pos = { ...goal };
        draw();
        return;
      }
      if (!raf) raf = requestAnimationFrame(step);
    };

    const settle = (name, animate = true) => {
      side = name;
      stage.dataset.side = name;
      const d = dockAt(name);
      ctrl.style.width = `${d.w}px`;
      goal = { x: d.x, y: d.y };
      docks.self.classList.toggle('held', name === 'self');
      docks.cloud.classList.toggle('held', name === 'cloud');
      // The filled button follows the controller: one primary action at a time.
      stage.querySelector('.zone-self .button')?.classList.toggle('ghost', name !== 'self');
      stage.querySelector('.zone-cloud .button')?.classList.toggle('ghost', name !== 'cloud');
      stage.querySelectorAll('.flip').forEach((f) => {
        f.querySelector('.you')?.setAttribute('aria-hidden', String(name !== 'self'));
        f.querySelector('.us')?.setAttribute('aria-hidden', String(name !== 'cloud'));
      });
      ctrl.querySelector('.ctrl-where').textContent = copy[name].where;
      const other = name === 'self' ? 'Zoomies Cloud' : 'your network';
      ctrl.setAttribute('aria-label', `Controller, ${copy[name].where.toLowerCase()}. Press to move it to ${other}.`);
      if (animate) glide();
      else {
        pos = { ...goal };
        draw();
      }
    };
    const announce = () => {
      if (status) status.textContent = copy[side].status;
    };

    // Dragging. A press that barely moves is a click, and a click swaps sides.
    let drag = null;
    ctrl.addEventListener('pointerdown', (event) => {
      if (event.button !== 0) return;
      drag = { id: event.pointerId, sx: event.clientX, sy: event.clientY, ox: pos.x, oy: pos.y, moved: false };
      ctrl.setPointerCapture(event.pointerId);
    });
    ctrl.addEventListener('pointermove', (event) => {
      if (!drag || event.pointerId !== drag.id) return;
      const dx = event.clientX - drag.sx;
      const dy = event.clientY - drag.sy;
      if (!drag.moved && Math.hypot(dx, dy) < 5) return;
      drag.moved = true;
      stage.classList.add('dragging');
      docks.self.classList.remove('held');
      docks.cloud.classList.remove('held');
      cancelAnimationFrame(raf);
      raf = 0;
      vel = { x: 0, y: 0 };
      pos = { x: drag.ox + dx, y: drag.oy + dy };
      // The side the controller is over lights up before it is let go.
      const centre = pos.x + ctrl.offsetWidth / 2;
      const near = Object.keys(docks).reduce((a, b) => {
        const da = dockAt(a);
        const db = dockAt(b);
        const ya = pos.y - da.y;
        const yb = pos.y - db.y;
        return Math.hypot(centre - (da.x + da.w / 2), ya) <= Math.hypot(centre - (db.x + db.w / 2), yb) ? a : b;
      });
      stage.dataset.side = near;
      draw();
    });
    const release = (event) => {
      if (!drag || event.pointerId !== drag.id) return;
      const moved = drag.moved;
      drag = null;
      stage.classList.remove('dragging');
      if (event.type === 'pointercancel') settle(side);
      else if (moved) settle(stage.dataset.side);
      else settle(side === 'self' ? 'cloud' : 'self');
      announce();
    };
    ctrl.addEventListener('pointerup', release);
    ctrl.addEventListener('pointercancel', release);
    // A pointer click is handled above; this is Enter and Space.
    ctrl.addEventListener('click', (event) => {
      if (event.detail !== 0) return;
      settle(side === 'self' ? 'cloud' : 'self');
      announce();
    });
    ctrl.addEventListener('keydown', (event) => {
      const to = { ArrowLeft: 'self', Home: 'self', ArrowRight: 'cloud', End: 'cloud' }[event.key];
      if (!to) return;
      event.preventDefault();
      if (to !== side) {
        settle(to);
        announce();
      }
    });
    Object.entries(docks).forEach(([name, dock]) =>
      dock.addEventListener('click', () => {
        if (name === side) return;
        settle(name);
        announce();
      }),
    );

    // The machines dial out: a dot climbs each wire every few seconds. It runs
    // only while the fork is on screen and the reader has not asked for less motion.
    let visible = false;
    let t0 = performance.now();
    const pulse = (now) => {
      if (!visible || reduced.matches) {
        wires.forEach((w) => w.dot.setAttribute('opacity', '0'));
        return;
      }
      if (!drag && !raf) draw();
      wires.forEach((w, i) => {
        const len = w.path.getTotalLength?.() ?? 0;
        if (!len) return;
        const p = ((now - t0) / 2400 + i * 0.27) % 1;
        const at = w.path.getPointAtLength(p * len);
        w.dot.setAttribute('cx', String(at.x));
        w.dot.setAttribute('cy', String(at.y));
        w.dot.setAttribute('opacity', String(Math.sin(p * Math.PI)));
      });
      requestAnimationFrame(pulse);
    };
    new IntersectionObserver(([entry]) => {
      const was = visible;
      visible = entry.isIntersecting;
      if (visible && !was) {
        t0 = performance.now();
        requestAnimationFrame(pulse);
      }
    }).observe(stage);

    new ResizeObserver(() => settle(side, false)).observe(stage);
    settle(side, false);
  });
})();
