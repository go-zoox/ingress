/**
 * 模拟数据：4 条路由，覆盖
 * - 无认证（www）
 * - OAuth2 + 正常免认证列表（api）
 * - OAuth2 + 会被校验拦截的列表（admin）
 * - handler backend（auth 不适用，static）
 */
window.MOCK = {
  rules: [
    {
      id: 'r1',
      enabled: true,
      host: 'www.example.com',
      host_type: 'exact',
      backend: {
        type: 'service',
        service: {
          name: 'web',
          protocol: 'http',
          port: 8080,
          auth: {
            type: 'basic',
            enabled: true,
            basic: { users: [{ username: 'demo' }] },
            exclude_paths: [],
          },
        },
      },
      paths: [{ path: '/', strip_prefix: true }],
      rate_limit: { requests: 300, period: 60 },
    },
    {
      id: 'r2',
      enabled: true,
      host: 'api.example.com',
      host_type: 'exact',
      backend: {
        type: 'service',
        service: {
          name: 'orders',
          protocol: 'http',
          port: 8080,
          auth: {
            type: 'oauth2',
            enabled: true,
            oauth2: {
              provider: 'github',
              client_id: 'Iv1.9f2c41d7',
              redirect_url: '',
              scopes: ['user:email'],
            },
            exclude_paths: [
              { value: '/healthz', matchType: 'auto' },
              { value: '/readyz', matchType: 'auto' },
              { value: '/favicon.ico', matchType: 'auto' },
              { value: '/assets/', matchType: 'auto' },
              { value: '^/api/v1/webhook/.*$', matchType: 'auto' },
            ],
          },
        },
      },
      paths: [{ path: '/v2/orders' }, { path: '/v2/users' }],
      rate_limit: { requests: 120, period: 60 },
    },
    {
      id: 'r3',
      enabled: true,
      host: 'admin.example.com',
      host_type: 'exact',
      backend: {
        type: 'service',
        service: {
          name: 'admin-portal',
          protocol: 'http',
          port: 3000,
          auth: {
            type: 'oauth2',
            enabled: true,
            oauth2: {
              provider: 'doreamon',
              client_id: 'admin-portal',
              redirect_url: 'https://admin.example.com/oauth2/callback',
              base_url: 'https://login.zcorky.com',
            },
            exclude_paths: [
              { value: '/oauth2/callback', matchType: 'auto' },
              { value: '/', matchType: 'prefix' },
              { value: '/public/', matchType: 'auto' },
              { value: '^(/assets/', matchType: 'regex' },
            ],
          },
        },
      },
      paths: [{ path: '/ui' }, { path: '/api' }],
      rate_limit: { requests: 60, period: 60 },
    },
    {
      id: 'r4',
      enabled: false,
      host: 'static.example.com',
      host_type: 'exact',
      backend: {
        type: 'handler',
        handler: {
          type: 'static',
          root_dir: '/var/www/static',
        },
      },
      paths: [],
    },
  ],
}
