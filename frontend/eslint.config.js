// PgPilot 前端 ESLint（flat config）
import js from '@eslint/js';
import svelte from 'eslint-plugin-svelte';
import tseslint from 'typescript-eslint';

export default tseslint.config(
  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...svelte.configs['flat/recommended'],
  {
    ignores: ['dist/', 'node_modules/', 'bindings/**', '**/*.svelte.ts'],
  },
  {
    // TS 自身处理未定义变量（window 等），关闭 no-undef。
    files: ['**/*.ts', '**/*.svelte'],
    languageOptions: { globals: { window: 'readonly', document: 'readonly', localStorage: 'readonly', console: 'readonly', setTimeout: 'readonly', clearTimeout: 'readonly', ResizeObserver: 'readonly', CustomEvent: 'readonly', Event: 'readonly', navigator: 'readonly' } },
    rules: {
      'no-undef': 'off',
      '@typescript-eslint/no-explicit-any': 'off',
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_' }],
      'svelte/no-unused-svelte-ignore': 'warn',
      // 小列表（设置项/筛选条件等）无虚拟滚动需求：降为提示。
      'svelte/require-each-key': 'warn',
      'svelte/no-useless-mustaches': 'warn',
      'svelte/prefer-svelte-reactivity': 'warn',
    },
  },
  {
    files: ['**/*.svelte'],
    languageOptions: {
      parserOptions: {
        parser: tseslint.parser,
        sourceType: 'module',
        ecmaVersion: 2022,
        extraFileExtensions: ['.svelte'],
      },
    },
  },
);
