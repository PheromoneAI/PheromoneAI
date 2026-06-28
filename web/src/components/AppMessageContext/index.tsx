import { App as AntdApp } from 'antd';
import React from 'react';

/**
 * AntD v6 推荐用法：通过 App 上下文消费 message / notification / modal。
 *
 * antd v6 静态方法（message.error 等）无法读取 ConfigProvider 上下文（主题 token），
 * 官方推荐用 App.useApp() 在组件内获取实例。
 *
 * 此组件在根布局包裹 <App>，业务组件用 const { message } = App.useApp() 取实例。
 *
 * @doc https://ant.design/components/app
 */
export const AppMessageContext: React.FC<{ children: React.ReactNode }> = ({
  children,
}) => {
  return <AntdApp>{children}</AntdApp>;
};

export default AppMessageContext;
