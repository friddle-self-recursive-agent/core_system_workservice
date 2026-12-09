/* ux-words.js —— 用户可见串禁用词族（一处维护：#45 黑话词 / #66 实现腔 / #196 诚实纪律）。
 * R-UX-3 防复发：屏头副标题（screenHead 第二参）/ 区块头（.sec-title）/ dh-sub / 全屏 tr() 串
 * 的第一读者是用户，不是维护者。数据来源、接口路径、渲染机制、交互规则、对内诚实纪律
 * 属于实现侧记账，出现在用户可见串即告警（web/test/ux-language.test.mjs 机械扫描）。 */

/** #45 黑话词族（面向用户的工程黑话）。 */
export const JARGON_45 = [
  '词形', 'findings', 'LRU', 'unbound', 'R-TYPE', 'DocReview', 'ApprovalNeeded',
  'scheme', '五族', 'severity', 'tagType', '白名单仓树',
];

/** #66 实现腔词族（数据来源 / 接口 / 投影渲染 / 展开交互规则）。 */
export const MECHANISM_66 = [
  '投影', '快照聚合', 'patch 增量', 'GET /v1/', '/v1/', '∪', '→',
  '默认展开', '零缓存', '单一写者', '归档行', '数据源：', '机械审核', 'scope=',
];

/** #196 诚实纪律词族（不冒充 / 显式缺席 / 写穿——对内工程约束，用户视角须译人话）。 */
export const DISCIPLINE_196 = ['不冒充', '显式缺席', '写穿'];

/** 合并词族（唯一维护面，去重）。 */
export const UX_BANNED = [...new Set([...JARGON_45, ...MECHANISM_66, ...DISCIPLINE_196])];

/** #196 验收口径：全屏 tr() 用户可见串扫描词族（其余词族仍守屏头/区块头三处）。 */
export const FULLSCAN_196 = ['GET /v1/', '∪', '不冒充', '显式缺席', '写穿'];
