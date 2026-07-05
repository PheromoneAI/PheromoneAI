import { MouseEvent } from 'react';

interface HoverStyleConfig {
  defaultBg?: string;
  hoverBg?: string;
  defaultBorder?: string;
  hoverBorder?: string;
  defaultColor?: string;
  hoverColor?: string;
  defaultWidth?: string;
  hoverWidth?: string;
}

/**
 * 自定义 Hook：处理 hover 状态下的样式变化
 * @param config 样式配置
 * @returns onMouseEnter 和 onMouseLeave 处理函数
 */
export function useHoverStyle(config: HoverStyleConfig = {}) {
  const {
    defaultBg = '#FFFFFF',
    hoverBg = '#F5F5F5',
    defaultBorder = '#E8E8E8',
    hoverBorder = '#D9D9D9',
    defaultColor = '#8C8C8C',
    hoverColor = '#1677FF',
    defaultWidth = '24px',
    hoverWidth = '28px',
  } = config;

  const handleMouseEnter = (e: MouseEvent<HTMLElement>) => {
    const target = e.currentTarget;
    target.style.backgroundColor = hoverBg;
    if (config.defaultBorder) target.style.borderColor = hoverBorder;
    if (config.defaultColor) target.style.color = hoverColor;
    if (config.defaultWidth) target.style.width = hoverWidth;
  };

  const handleMouseLeave = (e: MouseEvent<HTMLElement>) => {
    const target = e.currentTarget;
    target.style.backgroundColor = defaultBg;
    if (config.defaultBorder) target.style.borderColor = defaultBorder;
    if (config.defaultColor) target.style.color = defaultColor;
    if (config.defaultWidth) target.style.width = defaultWidth;
  };

  return { onMouseEnter: handleMouseEnter, onMouseLeave: handleMouseLeave };
}
