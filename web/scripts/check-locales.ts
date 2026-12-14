/**
 * 语言包键位一致性校验（ADR-0009 门禁）：zh/en 两份 JSON 的键集合必须完全一致，
 * 防止「加了中文忘了英文」。`bun run check:locales`，挂进 make test-web 与 CI web job。
 */
import zh from '../src/locales/zh.json'
import en from '../src/locales/en.json'

function flatten(obj: Record<string, unknown>, prefix = ''): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null
      ? flatten(v as Record<string, unknown>, `${prefix}${k}.`)
      : [`${prefix}${k}`],
  )
}

const zhKeys = new Set(flatten(zh))
const enKeys = new Set(flatten(en))
const onlyZh = [...zhKeys].filter((k) => !enKeys.has(k))
const onlyEn = [...enKeys].filter((k) => !zhKeys.has(k))

if (onlyZh.length > 0 || onlyEn.length > 0) {
  console.error('语言包键位不一致：')
  if (onlyZh.length > 0) console.error('  仅 zh 有:', onlyZh)
  if (onlyEn.length > 0) console.error('  仅 en 有:', onlyEn)
  process.exit(1)
}
console.log(`check:locales OK（${zhKeys.size} 个键，zh/en 一致）`)
