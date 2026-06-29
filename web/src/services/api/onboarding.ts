import { useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * Onboarding 服务端态 hooks。
 *
 * 后端契约：internal/team/handler/handler.go onboarding
 * - GET /api/onboarding → OnboardingResponse{ has_team, team_count, suggestion }
 *
 * 用于登录后决定跳 /teams 还是 /onboarding，以及 onboarding 页「已加入，刷新」。
 */

/** GET /api/onboarding — 当前用户是否有 Team */
export function useOnboarding() {
  return useQuery<API.OnboardingResponse>({
    queryKey: ['onboarding'] as const,
    queryFn: () => api.get<API.OnboardingResponse>('/api/onboarding'),
  });
}
