/** How long a window takes to animate out; matches --duration-fast plus a frame. */
export const exitDuration = 140;

/**
 * Whether to animate. False when the user asked the system for reduced
 * motion, and where matchMedia is missing (tests), so changes stay
 * immediate there.
 */
export function prefersMotion(): boolean {
  return typeof window.matchMedia === 'function' && !window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}
