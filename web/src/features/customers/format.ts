/** A whole number with thousands grouping, for revenue and size (LAUN-287). */
export function formatNumber(n: number): string {
  return new Intl.NumberFormat('en-US').format(n);
}
