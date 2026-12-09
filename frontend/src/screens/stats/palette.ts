const order = [1, 2, 3, 4, 0];

export const seriesColor = (i: number) => `var(--series-${order[i % order.length]})`;
