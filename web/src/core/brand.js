/* brand.js —— Fio 品牌词唯一源（#60 用户裁决：2026-11-29）。
 *   Fio = friddle-self-recursive-agent 体系品牌名 + agent 对象标准名；品牌名不翻译（EN 词典
 *   同形），书面语首次全称「Fio（friddle-self-recursive-agent）」，后文 Fio。
 *   对象命名族=Fio / Fio-<role>（Fio-dev、Fio-loop）——role 空=标准名。
 *   边界：技术标识（core-headless 对象名、CoreConsoleWeb 全局、data-core-console 容器约定）
 *   非品牌词——保留旧名兼容 run 留痕 / 插件契约，投影面双读，不在本文件扩散。 */

export const BRAND = 'Fio';
export const BRAND_FULL = 'Fio（friddle-self-recursive-agent）';

/** 品牌命名族：role 空=标准名 Fio；非空=Fio-<role>（如 Fio-dev / Fio-loop）。 */
export function brandRole(role) {
  return role ? BRAND + '-' + role : BRAND;
}
