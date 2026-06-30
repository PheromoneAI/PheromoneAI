# Spec Delta: web-frontend

## ADDED Requirements

### Requirement: 监控外置到 Grafana

系统 SHALL 在 v0.1 不在 Web 实现监控面板，指标可视化全部由外部 Grafana Dashboard 承担。

#### Scenario: 监控入口

- **GIVEN** Agent 详情页设置 Tab
- **WHEN** 用户点击「打开监控面板」
- **THEN** 新窗口跳转 Grafana URL（配置 `config.grafana_base_url`）
- **AND** URL 带 `?var-agent_id={agent_id}` 自动过滤

#### Scenario: 缺省 Grafana 配置

- **WHEN** `grafana_base_url` 留空
- **THEN** Web 不显示「打开监控面板」按钮
- **AND** 用户可通过其他渠道访问 Grafana
