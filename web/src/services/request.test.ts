import { describe, it, expect, beforeEach, vi } from 'vitest';
import { message } from 'antd';

// @umijs/max 是框架包，测试环境整体 mock（避免加载真实框架触发 esbuild 问题）
vi.mock('@umijs/max', () => ({
  history: { push: vi.fn() },
}));

import { errorConfig } from './request';
import { request } from '@/app';
import { getJWT, setJWT } from '@/utils/jwt';

// 构造一个类 AxiosError 的对象（不依赖真实 axios 实例）
function makeAxiosError(opts: {
  status?: number;
  data?: API.ErrorResponse;
  message?: string;
}): unknown {
  return {
    message: opts.message ?? 'network error',
    response: {
      status: opts.status,
      data: opts.data,
    },
  };
}

function makeAxiosResponse(opts: {
  status?: number;
  data?: API.ErrorResponse;
}): unknown {
  return {
    status: opts.status,
    data: opts.data,
  };
}

describe('request 拦截器', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.clearAllMocks();
  });

  describe('JWT 自动注入', () => {
    it('有 JWT 时注入 Authorization: Bearer 头', () => {
      setJWT('my-jwt-123');
      const config: Record<string, unknown> = { headers: { 'X-Foo': 'bar' } };
      const interceptors = request.requestInterceptors as Array<
        (c: Record<string, unknown>) => Record<string, unknown>
      >;
      const interceptor = interceptors[0];
      expect(interceptor).toBeDefined();
      const result = interceptor!(config);
      expect((result.headers as Record<string, string>).Authorization).toBe(
        'Bearer my-jwt-123',
      );
      // 保留原有 header
      expect((result.headers as Record<string, string>)['X-Foo']).toBe('bar');
    });

    it('无 JWT 时不注入 Authorization', () => {
      setJWT(null);
      const config: Record<string, unknown> = { headers: {} };
      const interceptors = request.requestInterceptors as Array<
        (c: Record<string, unknown>) => Record<string, unknown>
      >;
      const interceptor = interceptors[0];
      expect(interceptor).toBeDefined();
      const result = interceptor!(config);
      expect((result.headers as Record<string, string>).Authorization).toBeUndefined();
    });

    it('getJWT / setJWT 读写 localStorage', () => {
      setJWT('abc');
      expect(getJWT()).toBe('abc');
      setJWT(null);
      expect(getJWT()).toBeNull();
    });
  });

  describe('errorHandler', () => {
    it('401 不弹 message（由响应拦截器处理跳转）', () => {
      const err = makeAxiosError({ status: 401, data: { error: 'unauthorized', message: '未登录' } });
      (errorConfig.errorHandler as (e: unknown) => void)(err);
      expect(message.error).not.toHaveBeenCalled();
    });

    it('4xx 业务错误弹 message.error(message)', () => {
      const err = makeAxiosError({
        status: 403,
        data: { error: 'forbidden', message: '无权访问该 Agent' },
      });
      (errorConfig.errorHandler as (e: unknown) => void)(err);
      expect(message.error).toHaveBeenCalledWith('无权访问该 Agent');
    });

    it('409 业务冲突不弹 message（交给调用方字段级处理）', () => {
      const err = makeAxiosError({
        status: 409,
        data: { error: 'team_name_taken', message: 'a team with this name already exists' },
      });
      (errorConfig.errorHandler as (e: unknown) => void)(err);
      expect(message.error).not.toHaveBeenCalled();
    });

    it('5xx 无 body 时弹默认错误信息', () => {
      const err = makeAxiosError({ status: 500, message: 'Internal Server Error' });
      (errorConfig.errorHandler as (e: unknown) => void)(err);
      expect(message.error).toHaveBeenCalledWith('Internal Server Error');
    });

    it('无 response 时弹兜底文案', () => {
      const err = { message: 'Network Error' };
      (errorConfig.errorHandler as (e: unknown) => void)(err);
      expect(message.error).toHaveBeenCalledWith('Network Error');
    });
  });

  describe('errorThrower', () => {
    it('body 含 message 时抛出 Error', () => {
      const res = makeAxiosResponse({
        status: 422,
        data: { error: 'invalid', message: '名称已存在' },
      });
      expect(() => {
        (errorConfig.errorThrower as (r: unknown) => void)(res);
      }).toThrow('名称已存在');
    });

    it('body 无 message 时不抛出', () => {
      const res = makeAxiosResponse({ status: 200, data: undefined });
      expect(() => {
        (errorConfig.errorThrower as (r: unknown) => void)(res);
      }).not.toThrow();
    });
  });
});
