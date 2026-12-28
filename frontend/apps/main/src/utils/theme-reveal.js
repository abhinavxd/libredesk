import { nextTick } from 'vue'

// Applies a theme change and shows it in a circle that grows from the clicked point.
export function revealTheme ({ clientX: x, clientY: y }, applyTheme) {
  if (!document.startViewTransition || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    applyTheme()
    return
  }
  const radius = Math.hypot(Math.max(x, window.innerWidth - x), Math.max(y, window.innerHeight - y))
  const transition = document.startViewTransition(() => {
    applyTheme()
    return nextTick()
  })
  // The browser rejects ready when a second switch or a hidden tab cancels this one.
  transition.ready.then(
    () =>
      document.documentElement.animate(
        { clipPath: [`circle(0 at ${x}px ${y}px)`, `circle(${radius}px at ${x}px ${y}px)`] },
        { duration: 500, easing: 'cubic-bezier(0.77, 0, 0.175, 1)', pseudoElement: '::view-transition-new(root)' }
      ),
    () => {}
  )
}
