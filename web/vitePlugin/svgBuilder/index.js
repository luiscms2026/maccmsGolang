import fs from 'fs'
import path from 'path'

// 递归收集目录下所有 .svg 文件
const collectSvgFiles = (dir, list = []) => {
  let entries
  try {
    entries = fs.readdirSync(dir, { withFileTypes: true })
  } catch {
    return list
  }
  for (const entry of entries) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      collectSvgFiles(full, list)
    } else if (entry.isFile() && entry.name.toLowerCase().endsWith('.svg')) {
      list.push(full)
    }
  }
  return list
}

// 将单个 svg 文件内容转换为 <symbol>，符号 id 与 src/core/global.js 注册的 key 一致
const createSymbol = (id, svg) => {
  const cleaned = svg
    .replace(/<\?xml[\s\S]*?\?>/g, '')
    .replace(/<!DOCTYPE[\s\S]*?>/gi, '')
    .replace(/<!--[\s\S]*?-->/g, '')
  const viewBox =
    cleaned.match(/viewBox\s*=\s*["']([^"']+)["']/i)?.[1] || '0 0 1024 1024'
  const inner = cleaned
    .replace(/<svg[^>]*>/i, '')
    .replace(/<\/svg\s*>/i, '')
    .trim()
  return `<symbol id="${id}" viewBox="${viewBox}">${inner}</symbol>`
}

// 等价于已下架的 vite-auto-import-svg：扫描目录生成 svg sprite，注入 index.html
export function svgBuilder(dirs, _base, _outDir, _assetsDir, _mode) {
  let root = process.cwd()

  const generateSymbols = () => {
    const symbols = []
    for (const dir of dirs) {
      const absDir = path.resolve(root, dir)
      const files = collectSvgFiles(absDir)
      for (const file of files) {
        const iconName = path.basename(file, '.svg')
        const rel = path.relative(root, file).split(path.sep)
        // src/plugin/<pluginName>/... 下图标加插件名前缀，与 global.js 保持一致
        let id
        if (rel[0] === 'src' && rel[1] === 'plugin') {
          id = `${rel[2]}-${iconName}`
        } else {
          id = iconName
        }
        symbols.push(createSymbol(id, fs.readFileSync(file, 'utf-8')))
      }
    }
    return symbols
  }

  return {
    // 必须叫 svg-transform：vite-check-multiple-dom 的 closeBundle 会清空 dist/index.html，
    // 仅当存在名为 svg-transform 的插件时才跳过（与原 vite-auto-import-svg 同名保持一致）。
    name: 'svg-transform',
    configResolved(resolvedConfig) {
      root = resolvedConfig.root
    },
    transformIndexHtml() {
      const symbols = generateSymbols()
      if (symbols.length === 0) return
      return [
        {
          tag: 'svg',
          attrs: {
            xmlns: 'http://www.w3.org/2000/svg',
            'xmlns:xlink': 'http://www.w3.org/1999/xlink',
            'aria-hidden': 'true',
            style: 'position:absolute;width:0;height:0;overflow:hidden'
          },
          children: symbols.join(''),
          injectTo: 'body-prepend'
        }
      ]
    }
  }
}

export default svgBuilder
