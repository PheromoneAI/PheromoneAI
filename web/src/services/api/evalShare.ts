import { useQuery } from '@tanstack/react-query';

/**
 * 评估分享报告 hooks（公开端点，无 JWT）。
 *
 * 后端契约：internal/eval/handler/share.go getShareLink
 * - GET /share/eval/:token  → { run, results, steps }（200）
 *   - 401 share_password_required：需带 X-Share-Password header 重试
 *   - 410 share_token_expired：报告已过期
 *   - 401 share_token_invalid：token 无效
 *
 * 路由在独立无 JWT 组（cmd/admin RegisterShare），前端用原生 fetch 自行注入
 * X-Share-Password（api 封装会带 JWT + 401 跳登录，不适合公开页）。
 */

export interface FetchShareReportArgs {
  token: string;
  password?: string;
}

/** 拉取分享报告。401 密码缺失时抛 { code:'share_password_required' } 让上层弹密码框。 */
export async function fetchShareReport({
  token,
  password,
}: FetchShareReportArgs): Promise<API.EvalShareReport> {
  const headers: Record<string, string> = {};
  if (password) headers['X-Share-Password'] = password;
  const res = await fetch(`/share/eval/${token}`, { headers });
  if (!res.ok) {
    let code = `http_${res.status}`;
    let message = `请求失败（${res.status}）`;
    try {
      const body = (await res.json()) as API.ErrorResponse;
      code = body.error ?? code;
      message = body.message ?? message;
    } catch {
      // 非 JSON 错误体，用默认 code/message
    }
    const err = new Error(message) as Error & { code: string; status: number };
    err.code = code;
    err.status = res.status;
    throw err;
  }
  return (await res.json()) as API.EvalShareReport;
}

/** GET /share/eval/:token — 分享报告（带密码重试由调用方控制 enabled/password）。 */
export function useShareReport(token: string | undefined, password?: string) {
  return useQuery<API.EvalShareReport, Error & { code?: string; status?: number }>({
    queryKey: ['eval', 'share', token, password ?? ''],
    queryFn: () => fetchShareReport({ token: token!, password }),
    enabled: !!token,
    retry: false, // 401/410 不重试，交给 UI 处理
  });
}

export { fetchShareReport as fetchEvalShareReport };
