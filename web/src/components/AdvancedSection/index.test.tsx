import { describe, it, expect } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen } from '@testing-library/react';
import AdvancedSection from './index';

describe('AdvancedSection', () => {
  it('默认渲染标题且内容默认收起', () => {
    render(
      <AdvancedSection>
        <div data-testid="hidden-content">隐藏内容</div>
      </AdvancedSection>,
    );
    expect(screen.getByText('高级选项')).toBeInTheDocument();
    // 收起态下 children 不应出现在可见文本中（Collapse 未展开）
    expect(screen.queryByText('隐藏内容')).not.toBeInTheDocument();
  });

  it('支持自定义标题', () => {
    render(<AdvancedSection title="推理参数">x</AdvancedSection>);
    expect(screen.getByText('推理参数')).toBeInTheDocument();
    expect(screen.queryByText('高级选项')).not.toBeInTheDocument();
  });

  it('defaultOpen=true 时内容默认展开可见', () => {
    render(
      <AdvancedSection defaultOpen>
        <div>展开内容</div>
      </AdvancedSection>,
    );
    expect(screen.getByText('展开内容')).toBeInTheDocument();
  });
});
