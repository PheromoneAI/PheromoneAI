import { describe, it, expect } from 'vitest';
import { diffPercent, diffDirection } from './DiffTable';

describe('DiffTable 纯函数', () => {
  describe('diffPercent', () => {
    it('正常计算 (B-A)/|A|', () => {
      expect(diffPercent(100, 120)).toBeCloseTo(0.2, 5); // +20%
      expect(diffPercent(120, 100)).toBeCloseTo(-1 / 6, 5); // -16.7%
    });

    it('A=0 B>0 返回 1（+100%）', () => {
      expect(diffPercent(0, 50)).toBe(1);
    });

    it('A=0 B=0 返回 0', () => {
      expect(diffPercent(0, 0)).toBe(0);
    });

    it('A=B 返回 0', () => {
      expect(diffPercent(80, 80)).toBe(0);
    });
  });

  describe('diffDirection', () => {
    it('higherIsBetter：B>A 为 better', () => {
      expect(diffDirection(0.8, 0.9, true)).toBe('better');
      expect(diffDirection(0.9, 0.8, true)).toBe('worse');
    });

    it('!higherIsBetter（tokens/duration）：B<A 为 better', () => {
      expect(diffDirection(1000, 800, false)).toBe('better');
      expect(diffDirection(800, 1000, false)).toBe('worse');
    });

    it('A=B 为 same', () => {
      expect(diffDirection(100, 100, true)).toBe('same');
      expect(diffDirection(100, 100, false)).toBe('same');
    });
  });
});
