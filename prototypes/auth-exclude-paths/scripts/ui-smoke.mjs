/**
 * 交互冒烟测试（无需安装依赖）：
 *   node scripts/ui-smoke.mjs
 *
 * 自动拉起 headless chromium（需要本机有 chromium / chromium-browser / google-chrome，
 * 也可用 CHROMIUM_BIN 指定），通过 CDP 驱动页面，校验「免认证路径」编辑全流程：
 * 列表摘要 → 认证分区 → 自动推断 → 试算 → 校验拦截 → 添加 → 保存 → 发布 → 详情 / 空态 / 错误态。
 * 默认使用 9224 调试端口，可改 CDP_PORT；端口被占用时会直接失败。
 */
import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const ROOT = dirname(dirname(fileURLToPath(import.meta.url)))
const FILE_URL = pathToFileURL(join(ROOT, 'index.html')).href
const CDP_PORT = Number(process.env.CDP_PORT || 9224)
const CDP_HTTP = 'http://127.0.0.1:' + CDP_PORT

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function checkPortFree() {
  try {
    await fetch(CDP_HTTP + '/json/version', { signal: AbortSignal.timeout(800) })
    throw new Error('调试端口 ' + CDP_PORT + ' 已被占用，请先关闭占用进程或设置 CDP_PORT')
  } catch (error) {
    if (error.name === 'TimeoutError' || error.name === 'TypeError' || /fetch failed/.test(error.message)) return
    throw error
  }
}

async function launchBrowser(userDataDir) {
  if (typeof WebSocket === 'undefined') {
    throw new Error('当前 Node 版本没有内置 WebSocket，请使用 Node >= 22')
  }
  const args = [
    '--headless=new',
    '--no-sandbox',
    '--disable-gpu',
    '--remote-debugging-port=' + CDP_PORT,
    '--user-data-dir=' + userDataDir,
    'about:blank',
  ]
  const candidates = [process.env.CHROMIUM_BIN, 'chromium', 'chromium-browser', 'google-chrome', 'google-chrome-stable'].filter(Boolean)

  for (const bin of candidates) {
    const child = spawn(bin, args, { stdio: 'ignore' })
    const failed = await new Promise((resolve) => {
      const timer = setTimeout(() => resolve(false), 400)
      child.once('error', () => {
        clearTimeout(timer)
        resolve(true)
      })
    })
    if (!failed) return child
    try {
      child.kill()
    } catch {
      /* ignore */
    }
  }
  throw new Error('未找到 chromium / chromium-browser / google-chrome（可用 CHROMIUM_BIN 指定路径）')
}

async function main() {
  await checkPortFree()
  const userDataDir = mkdtempSync(join(tmpdir(), 'auth-exclude-chrome-'))
  const browser = await launchBrowser(userDataDir)

  let ws
  try {
    let version
    for (let i = 0; i < 60 && !version; i++) {
      try {
        version = await fetch(CDP_HTTP + '/json/version').then((response) => response.json())
      } catch {
        await sleep(150)
      }
    }
    if (!version) throw new Error('chromium 调试端点未就绪')

    const target = await fetch(CDP_HTTP + '/json/new?' + encodeURIComponent(FILE_URL), { method: 'PUT' }).then((response) => response.json())
    ws = new WebSocket(target.webSocketDebuggerUrl)
    await new Promise((resolve, reject) => {
      ws.onopen = resolve
      ws.onerror = () => reject(new Error('CDP WebSocket 连接失败'))
    })

    let nextId = 0
    const pending = new Map()
    const exceptions = []
    ws.onmessage = (event) => {
      const message = JSON.parse(event.data)
      if (message.id && pending.has(message.id)) {
        const { resolve, reject } = pending.get(message.id)
        pending.delete(message.id)
        if (message.error) reject(new Error(JSON.stringify(message.error)))
        else resolve(message.result)
        return
      }
      if (message.method === 'Runtime.exceptionThrown') {
        const detail = message.params.exceptionDetails
        exceptions.push(detail.exception?.description || detail.text)
      }
    }

    const send = (method, params = {}) => {
      const id = ++nextId
      return new Promise((resolve, reject) => {
        pending.set(id, { resolve, reject })
        ws.send(JSON.stringify({ id, method, params }))
      })
    }

    const evaluate = async (expression) => {
      const result = await send('Runtime.evaluate', {
        expression,
        returnByValue: true,
        awaitPromise: true,
        userGesture: true,
      })
      if (result.exceptionDetails) {
        throw new Error('evaluate 失败: ' + (result.exceptionDetails.exception?.description || result.exceptionDetails.text))
      }
      return result.result.value
    }

    const waitFor = async (expression, timeout = 5000) => {
      const start = Date.now()
      while (Date.now() - start < timeout) {
        if (await evaluate(expression)) return true
        await sleep(80)
      }
      return false
    }

    const assert = (condition, label, extra) => {
      if (!condition) throw new Error('断言失败: ' + label + (extra === undefined ? '' : ' → ' + JSON.stringify(extra)))
      console.log('ok  ' + label)
    }

    const text = async (selector) => evaluate(`(document.querySelector(${JSON.stringify(selector)})?.textContent || '')`)
    const goto = async (query, hash) => {
      await send('Page.navigate', { url: FILE_URL + '?' + query + (hash || '') })
      await sleep(800)
    }

    await send('Runtime.enable')
    await send('Page.enable')
    await sleep(700)

    // 1. 路由列表：认证摘要
    assert((await evaluate("document.querySelectorAll('#rules-tbody tr').length")) === 4, '列表渲染 4 条规则')
    const r2Cell = await text('tr[data-id="r2"] td:nth-child(7)')
    assert(r2Cell.includes('OAuth2') && r2Cell.includes('免认证 5'), 'r2 认证列展示类型与免认证数量', r2Cell)
    const r4Cell = await text('tr[data-id="r4"] td:nth-child(7)')
    assert(r4Cell.includes('不适用'), 'handler backend 不展示免认证', r4Cell)

    // 2. 打开 r2 认证分区：自动推断 chip / YAML
    await goto('v=1', '#edit=r2')
    assert(await waitFor("!!document.querySelector('#rule-drawer')"), '编辑抽屉打开')
    const title = await text('#rule-drawer-title')
    assert(title.includes('#2') && title.includes('api.example.com'), '抽屉标题含规则序号与 Host', title)
    const layout = await evaluate("({ pageWidth: document.documentElement.scrollWidth, viewport: window.innerWidth, drawerWidth: document.querySelector('#rule-drawer .drawer').getBoundingClientRect().width })")
    assert(layout.pageWidth <= layout.viewport, '列表与抽屉无横向溢出', layout)
    assert(layout.drawerWidth <= layout.viewport - 24, '抽屉宽度适配视口', layout)
    const styles = await evaluate(`(() => {
      const get = (selector, prop) => getComputedStyle(document.querySelector(selector))[prop]
      return {
        drawerBg: get('#rule-drawer .drawer', 'backgroundColor'),
        rowDisplay: get('#rule-drawer .exclude-row', 'display'),
        rowCols: get('#rule-drawer .exclude-row', 'gridTemplateColumns'),
        primaryBg: get('#drawer-save', 'backgroundColor'),
        autoChip: get('#rule-drawer .exclude-type-chip.is-auto', 'color'),
      }
    })()`)
    assert(styles.drawerBg === 'rgb(18, 23, 31)' && styles.rowDisplay === 'grid', '抽屉与列表基础样式生效', styles)
    assert(styles.primaryBg === 'rgb(61, 214, 198)' && styles.autoChip === 'rgb(61, 214, 198)', '强调色 / 自动推断 chip 样式生效', styles)
    assert(styles.rowCols.split(' ').length >= 5, '免认证行按网格分列', styles.rowCols)
    assert((await evaluate("document.querySelectorAll('#rule-drawer .exclude-row').length")) === 5, 'r2 展示 5 条免认证路径')
    const chips = await evaluate("[...document.querySelectorAll('#rule-drawer .exclude-type-chip')].map((el) => el.textContent)")
    assert(chips[2].includes('自动 → 精确') && chips[3].includes('自动 → 前缀') && chips[4].includes('自动 → 正则'), 'auto 推断结果可视（精确 / 前缀 / 正则）', chips)
    assert((await text('#exclude-count')).includes('5 条'), '计数徽标同步')
    assert((await text('#yaml-preview')).includes('exclude_paths'), 'YAML 片段包含 exclude_paths')

    // 3. 认证试算：命中 / 未命中
    await evaluate("document.querySelector('#trial-run').click()")
    assert(await waitFor("!!document.querySelector('.trial-result.is-excluded')"), '默认路径 /assets/app.css 免认证')
    assert((await text('.trial-result')).includes('第 4 条'), '试算指出命中的规则序号')
    await evaluate(`(() => {
      const input = document.querySelector('#trial-path')
      input.value = '/v2/orders'
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })()`)
    await evaluate("document.querySelector('#trial-run').click()")
    assert((await text('.trial-result')).includes('需要认证'), '未命中路径提示需要认证')

    // 4. 全匹配规则：红框 + 保存禁用
    await evaluate(`(() => {
      const input = document.querySelectorAll('#rule-drawer .exclude-input')[0]
      input.value = '/'
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })()`)
    assert(await waitFor("document.querySelectorAll('#rule-drawer .exclude-row')[0].dataset.state === 'error'"), '全匹配规则标红')
    assert((await text('#rule-drawer .exclude-row')).includes('命中所有路径'), '全匹配给出错误说明')
    assert((await evaluate("document.querySelector('#drawer-save').disabled")) === true, '存在错误时保存禁用')
    assert((await text('#validation-summary')).includes('保存已禁用'), '校验汇总提示保存禁用')
    await evaluate(`(() => {
      const input = document.querySelectorAll('#rule-drawer .exclude-input')[0]
      input.value = '/healthz'
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })()`)
    assert(await waitFor("document.querySelector('#drawer-save').disabled === false"), '修复后保存恢复可用')

    // 5. 添加路径弹窗：实时预览 + 写入列表
    await evaluate("document.querySelector('.exclude-head [data-act=\"open-add\"]').click()")
    assert(await waitFor("!!document.querySelector('#add-modal')"), '添加弹窗打开')
    await evaluate(`(() => {
      const input = document.querySelector('#add-value')
      input.value = '/static/*'
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })()`)
    const preview = await text('#add-preview')
    assert(preview.includes('前缀') && preview.includes('自动识别为 前缀'), '结尾 * 自动识别为前缀并预览', preview)
    await evaluate("document.querySelector('#add-submit').click()")
    assert(await waitFor("!document.querySelector('#add-modal') && document.querySelectorAll('#rule-drawer .exclude-row').length === 6"), '路径添加后列表 6 条')
    assert((await text('#exclude-count')).includes('6 条'), '计数更新为 6 条')
    assert((await text('#yaml-preview')).includes('/static/*'), 'YAML 片段包含新路径')

    // 6. 保存草稿：列表摘要 + 未保存标记
    await evaluate("document.querySelector('#drawer-save').click()")
    assert(await waitFor("!document.querySelector('#rule-drawer')"), '保存后抽屉关闭')
    assert(await evaluate("!document.querySelector('#dirty-badge').hidden"), '出现未保存标记')
    assert((await text('tr[data-id="r2"] td:nth-child(7)')).includes('免认证 6'), '列表认证列更新为 6 条')
    assert((await evaluate("document.querySelector('#btn-publish').disabled")) === false, '保存与发布按钮可用')

    // 7. 保存并发布：diff + 模拟 reload
    await evaluate("document.querySelector('#btn-publish').click()")
    assert(await waitFor("!!document.querySelector('#publish-modal')"), '发布弹窗打开')
    const diff = await text('#publish-diff')
    assert(diff.includes('/static/*') && diff.includes('api.example.com'), 'diff 展示新增路径', diff.slice(0, 200))
    assert((await text('#publish-modal')).includes('认证会话'), '发布确认提示缓存重置与会话影响')
    await evaluate("document.querySelector('#publish-confirm').click()")
    assert(await waitFor("!document.querySelector('#publish-modal')", 6000), '发布完成后弹窗关闭')
    assert(await waitFor("document.querySelector('#dirty-badge').hidden"), '发布后未保存标记消失')
    const toasts = await evaluate("[...document.querySelectorAll('.toast')].map((el) => el.textContent)")
    assert(toasts.some((toastText) => toastText.includes('已发布')), 'toast 提示已发布', toasts)

    // 8. r3 错误态：回调冲突 / 全匹配 / 非法正则
    await goto('v=2', '#edit=r3')
    assert(await waitFor("!!document.querySelector('#rule-drawer')"), 'r3 抽屉打开')
    assert((await evaluate("document.querySelectorAll('#rule-drawer .exclude-row').length")) === 4, 'r3 展示 4 条问题数据')
    const states = await evaluate("[...document.querySelectorAll('#rule-drawer .exclude-row')].map((row) => row.dataset.state)")
    assert(states[0] === 'error' && states[1] === 'error' && states[3] === 'error', '三条规则标红（回调 / 全匹配 / 非法正则）', states)
    const issues = await evaluate("[...document.querySelectorAll('#rule-drawer .exclude-row')].map((row) => row.querySelector('[data-role=\"issues\"]').textContent)")
    assert(issues[0].includes('回调'), '回调路径冲突有提示', issues[0])
    assert(issues[1].includes('命中所有路径'), '全匹配有提示', issues[1])
    assert(issues[3].includes('正则'), '非法正则有提示', issues[3])
    assert((await text('#validation-summary')).includes('存在 4 个错误'), '校验汇总统计 4 个错误')
    assert((await evaluate("document.querySelector('#drawer-save').disabled")) === true, '错误态保存禁用')

    // 9. r1 空态：认证已开启但未配置免认证路径
    await goto('v=3', '#edit=r1')
    assert(await waitFor("!!document.querySelector('#rule-drawer')"), 'r1 抽屉打开')
    assert((await evaluate("document.querySelectorAll('#rule-drawer .exclude-row').length")) === 0, '空态无路径行')
    assert(await evaluate("!!document.querySelector('#rule-drawer .exclude-empty')"), '空态引导添加第一条')
    assert((await evaluate("document.querySelector('.exclude-head [data-act=\"open-add\"]').disabled")) === false, '已有认证类型时添加按钮可用')

    // 10. 详情页：免认证路径摘要
    await goto('v=4', '#detail=r2')
    assert(await waitFor("!document.querySelector('#view-detail').hidden"), '路由详情打开')
    assert((await evaluate("document.querySelectorAll('#view-detail .detail-path-row').length")) === 5, '详情展示 5 条免认证路径')
    assert((await text('#view-detail')).includes('免认证'), '详情包含免认证摘要')

    // 11. Esc 关闭抽屉 + 无未捕获异常
    await goto('v=5', '#edit=r2')
    await waitFor("!!document.querySelector('#rule-drawer')")
    await evaluate("document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))")
    assert(await waitFor("!document.querySelector('#rule-drawer')"), 'Esc 关闭抽屉')

    assert(exceptions.length === 0, '无未捕获 JS 异常', exceptions)
    console.log('\nall UI checks passed')
  } finally {
    try {
      ws?.close()
    } catch {
      /* ignore */
    }
    browser.kill('SIGTERM')
    await sleep(300)
    rmSync(userDataDir, { recursive: true, force: true })
  }
}

main().catch((error) => {
  console.error('\nFAILED: ' + error.message)
  process.exitCode = 1
})
