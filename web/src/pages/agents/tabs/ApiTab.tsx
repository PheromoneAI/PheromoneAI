import CredentialPanel from '@/components/agent/CredentialPanel';

interface ApiTabProps {
  name: string;
}

/**
 * API Tab：Bearer Token / AK·SK / curl 示例。
 * 主体由 CredentialPanel 封装（add-web-agent-detail-tabs tasks 12/13）。
 */
export default function ApiTab({ name }: ApiTabProps) {
  return <CredentialPanel agentName={name} />;
}
