# 死视图归档（2026-12-11，P2-NG1 修复）

26 个未被 router/index.js 引用、也未被任何组件相对导入的视图。
来源：业务系统链路深度重审报告 V2 / P2-NG1（交叉验证脚本复算：router 命中 68 + 组件间引用 6 = 94-26）。

已知活链路问题：views/alert/events.vue:161 push 到 `/alert/events/detail`，
该路由不存在（alert/detail.vue 在本归档中）。若需恢复详情页：
1. 从本目录移回 `alert/detail.vue` 到 `views/alert/`
2. 在 router/index.js children 中加：
   `{ path: 'alert/events/detail', name: 'AlertEventDetail', component: () => import('@/views/alert/detail.vue'), meta: { title: '告警详情', perm: 'alert' } }`

恢复任一视图 = 移回 views/ 对应路径 + 补路由，其余文件不需要改。
