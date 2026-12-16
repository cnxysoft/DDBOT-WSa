const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { test } = require('node:test');

const source = fs.readFileSync(path.join(__dirname, '../web/js/app.js'), 'utf8');

// 按大括号配对取出一段函数源码：订阅分组是纯函数，单独拿出来验证，
// 不需要构造整个 DOM 环境。
function extractFunction(name) {
  const start = source.indexOf('function ' + name + '(');
  assert.ok(start >= 0, `function ${name} not found`);
  let depth = 0;
  for (let i = source.indexOf('{', start); i < source.length; i++) {
    if (source[i] === '{') depth++;
    else if (source[i] === '}') {
      depth--;
      if (depth === 0) return source.slice(start, i + 1);
    }
  }
  throw new Error('unbalanced braces in ' + name);
}

function context() {
  return vm.createContext({
    collapsedSubGroups: new Set(),
    PLATFORM_META: { bilibili: { name: '哔哩哔哩' } },
    SUB_TYPE_NAMES: { live: '直播' },
    esc: (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c])),
  });
}

function loadFunctions(ctx, names) {
  const code = names.map(extractFunction).join('\n') +
    '\nthis.out = { ' + names.map((n) => `${n}: ${n}`).join(', ') + ' };';
  vm.runInContext(code, ctx);
  return ctx.out;
}

const funcs = loadFunctions(context(), ['subGroupKey', 'groupSubscriptions', 'subsGroupAvatarHTML', 'subItemHTML', 'subsGroupHTML']);

test('同一个内部群号的订阅聚成一个条目，顺序与索引保持不变', () => {
  const subs = [
    { site: 'bilibili', id: 1, type: 'live', groupCode: 1, official: true, groupName: '官方群' },
    { site: 'bilibili', id: 2, type: 'live', groupCode: 7, official: true, groupName: '另一个群' },
    { site: 'bilibili', id: 1, type: 'news', groupCode: 1, official: true, groupName: '官方群' },
  ];
  const groups = funcs.groupSubscriptions(subs);
  assert.equal(groups.length, 2);
  assert.equal(groups[0].key, '1');
  assert.equal(groups[0].items.length, 2);
  assert.deepEqual(Array.from(groups[0].items, (x) => x.index), [0, 2]);  assert.equal(groups[1].key, '7');
  assert.equal(groups[1].items.length, 1);
});

test('官方群有头像地址时用 img，没有时用群名首字生成占位头像', () => {
  const withAvatar = funcs.subsGroupAvatarHTML({ name: '官方测试群', avatar: 'https://example.com/a.png', code: 1, display: '官方测试群' });
  assert.match(withAvatar, /<img class="subs-group-avatar"/);
  assert.match(withAvatar, /https:\/\/example\.com\/a\.png/);

  const fallback = funcs.subsGroupAvatarHTML({ name: '官方测试群', avatar: '', code: 1, display: '官方测试群' });
  assert.match(fallback, /subs-group-avatar-gen/);
  assert.match(fallback, /--avatar-hue:/);
  assert.match(fallback, />官</);
});

test('官机条目显示头像、群名、内部群号和 openid；非官机只显示群号', () => {
  const official = funcs.subsGroupHTML({
    key: '1', code: 1, official: true, name: '官方测试群', avatar: '', openId: 'OPENID-0123456789abcdef',
    display: '官方测试群', items: [{ sub: { site: 'bilibili', id: 22625025, type: 'live', name: '测试对象' }, index: 0 }],
  });
  assert.match(official, /官方测试群/);
  assert.match(official, /内部群号 1/);
  assert.match(official, /OPENID-01234/);
  assert.match(official, /1 条订阅/);
  assert.match(official, /data-group-toggle="1"/);

  const plain = funcs.subsGroupHTML({
    key: '123456789', code: 123456789, official: false, name: '', avatar: '', openId: '', display: '123456789',
    items: [{ sub: { site: 'bilibili', id: 1, type: 'live', name: '测试对象' }, index: 0 }],
  });
  assert.match(plain, /群号 123456789/);
  assert.doesNotMatch(plain, /内部群号/);
  assert.match(plain, /<div class="subs-group-name">群号 123456789<\/div>/);
  assert.doesNotMatch(plain, /subs-group-avatar/);
});