import axios from 'axios'

// P1-55：鉴权分支修正 + 消除双 axios 实例的重复拦截器。
// 拦截器唯一实现在 src/main.js（全局 axios），这里复用同一实例，
// 保证 token 注入与 401/403 处理行为全站一致（403 只提示无权限，仅 401 才清 token 跳登录）。
export default axios
