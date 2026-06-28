import type { AxiosError, AxiosResponse } from 'axios';
import { message } from 'antd';

/**
 * 请求错误处理配置（供 src/app.tsx 的 request: RequestConfig 使用）。
 *
 * 后端统一错误响应体（见 internal/pkg/httperr）：{ error, message, request_id?, details? }
 * - 401：清 JWT + 跳 /login（在 app.tsx 的 responseInterceptors 处理）
 * - 4xx/5xx（非 401）：message.error 提示 message 字段，抛出错误让 React Query 标记失败
 *
 * 注意：umi 4 的 request 插件基于 axios，errorHandler 收到的是 AxiosError。
 */
export const errorConfig = {
  errorThrower: (res: AxiosResponse<API.ErrorResponse>) => {
    // 当响应体含业务错误时，抛出让 errorHandler 统一处理
    const body = res?.data;
    if (body && body.message) {
      const err = new Error(body.message) as Error & {
        response?: AxiosResponse;
        data?: API.ErrorResponse;
      };
      err.response = res;
      err.data = body;
      throw err;
    }
  },
  errorHandler: (error: AxiosError<API.ErrorResponse>) => {
    const status = error.response?.status;
    const body = error.response?.data;

    // 401 已在响应拦截器处理跳转，这里不重复提示
    if (status === 401) {
      return;
    }

    const msg = body?.message || error.message || '请求失败';
    message.error(msg);
  },
};

export default errorConfig;
