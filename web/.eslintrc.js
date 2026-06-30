module.exports = {
  extends: [require.resolve('@umijs/lint/dist/config/eslint')],
  rules: {
    '@typescript-eslint/no-explicit-any': 'warn',
    '@typescript-eslint/no-unused-vars': [
      'error',
      { argsIgnorePattern: '^_', varsIgnorePattern: '^_' },
    ],
    // 允许 function declaration 的前向引用（React 子组件定义在主组件后是常见模式；
    // @umijs/lint fabric 默认 functions:false 但被覆盖为裸 [2]，这里显式恢复）。
    '@typescript-eslint/no-use-before-define': [
      'error',
      { functions: false, classes: true, variables: true, enums: true, typedefs: true, ignoreTypeReferences: true },
    ],
  },
  ignorePatterns: ['dist', 'node_modules', 'src/.umi', 'src/.umi-production'],
};
