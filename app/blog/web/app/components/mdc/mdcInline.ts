import { defineComponent, h, ref } from 'vue'

export const MdcBadge = defineComponent({
  name: 'MdcBadge',
  props: {
    text: { type: String, default: '' },
    color: { type: String, default: '' },
  },
  setup(props, { slots }) {
    return () =>
      h(
        'span',
        {
          class: 'pill-badge',
          style: props.color ? { borderColor: props.color, color: props.color } : undefined,
        },
        slots.default?.() ?? props.text,
      )
  },
})

export const MdcKey = defineComponent({
  name: 'MdcKey',
  props: {
    code: { type: String, default: '' },
    text: { type: String, default: '' },
  },
  setup(props, { slots }) {
    return () =>
      h(
        'kbd',
        {
          style: {
            display: 'inline-block',
            padding: '0.1em 0.42em',
            border: '1px solid var(--c-border)',
            borderBottomWidth: '2px',
            borderRadius: '0.35em',
            backgroundColor: 'var(--c-bg-2)',
            fontFamily: 'var(--font-monospace)',
            fontSize: '0.82em',
            lineHeight: '1.3',
          },
        },
        slots.default?.() ?? (props.text || props.code),
      )
  },
})

export const MdcBlur = defineComponent({
  name: 'MdcBlur',
  props: {
    text: { type: String, default: '' },
  },
  setup(props, { slots }) {
    const revealed = ref(false)
    return () =>
      h(
        'span',
        {
          role: 'button',
          tabindex: 0,
          title: revealed.value ? undefined : '点击查看隐藏内容',
          style: {
            filter: revealed.value ? 'none' : 'blur(4.5px)',
            transition: 'filter 0.2s',
            cursor: 'pointer',
            borderRadius: '0.2em',
            padding: '0 0.15em',
          },
          onClick: () => {
            revealed.value = !revealed.value
          },
          onKeydown: (ev: KeyboardEvent) => {
            if (ev.key === 'Enter' || ev.key === ' ') {
              ev.preventDefault()
              revealed.value = !revealed.value
            }
          },
        },
        slots.default?.() ?? props.text,
      )
  },
})
