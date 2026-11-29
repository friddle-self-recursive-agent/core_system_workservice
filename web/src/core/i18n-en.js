/* i18n-en.js —— EN 词典装载器（#36 JSON 迁移，2026-11-29：词典本体在 ./locales/en.json——
 * 词典是数据不是逻辑，JSON 单源可同时被前端 bundle、测试与后端 internal/i18n 对照校验消费；
 * P 侧 core_system 为 pin 快照（chore(pin) 提交机制统一刷新），不在本仓双写）。
 * 维护纪律：屏内新增 t('中文') 后在 en.json 补一条；en.json 只维护已翻条目——缺译回退中文键
 * 本身（i18n.js 既有语义，诚实降级不冒充翻译）；历史同形条目（品牌词 Fio、中文、EN、kinds 等
 * 11 条）已不入 JSON——回退键本身=同形显示。#60：品牌词 Fio 不翻译，唯一源见 ./brand.js。 */

import enDict from './locales/en.json' with { type: 'json' };

/** 词典条目数组（i18n.js 既有消费形态不变——键=中文源词形，值=英文词形）。 */
export const enEntries = Object.entries(enDict);
