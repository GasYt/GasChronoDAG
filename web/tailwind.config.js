/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: {
        space: {
          950: '#07090D',
          900: '#0B0E14',
          850: '#0F131C',
          800: '#131824',
          750: '#181E2C',
          700: '#1E2638',
          600: '#2A354D',
          500: '#3B4968',
        },
        signal: {
          cyan: '#00E5FF',
          amber: '#FFB020',
          emerald: '#10B981',
          crimson: '#FF4D6A',
          violet: '#A855F7',
        },
      },
      fontFamily: {
        sans: [
          'Inter',
          '-apple-system',
          'BlinkMacSystemFont',
          '"Segoe UI"',
          'Roboto',
          'sans-serif',
        ],
        mono: [
          '"JetBrains Mono"',
          '"Cascadia Code"',
          '"Fira Code"',
          'Consolas',
          'ui-monospace',
          'SFMono-Regular',
          'monospace',
        ],
      },
      boxShadow: {
        'glow-cyan': '0 0 16px rgba(0, 229, 255, 0.24)',
        'glow-emerald': '0 0 16px rgba(16, 185, 129, 0.24)',
        'glow-amber': '0 0 16px rgba(255, 176, 32, 0.24)',
        'glow-crimson': '0 0 16px rgba(255, 77, 106, 0.28)',
      },
    },
  },
  plugins: [],
};
