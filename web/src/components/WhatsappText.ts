import { h, type FunctionalComponent, type VNodeChild } from 'vue';

const mark = (sign: string) => String.raw`(?<![\p{L}\p{N}${sign}])${sign}(?=\S)([^${sign}\n]*[^${sign}\s])${sign}(?![\p{L}\p{N}${sign}])`;
const pattern = new RegExp(
  [
    '```([\\s\\S]+?)```',
    '`([^`\\n]+)`',
    String.raw`(https?:\/\/[^\s]*[^\s.,;:!?)\]}'"*_~])`,
    mark('\\*'),
    mark('_'),
    mark('~'),
  ].join('|'),
  'gu',
);

/** Reads WhatsApp's markup into nodes, so message text never becomes HTML. */
function render(text: string): VNodeChild[] {
  const nodes: VNodeChild[] = [];
  let end = 0;
  for (const match of text.matchAll(pattern)) {
    const [whole, block, code, link, bold, italic, strike] = match;
    nodes.push(text.slice(end, match.index));
    end = match.index + whole.length;
    if (block ?? code) nodes.push(h('code', { class: 'font-mono text-[0.92em]' }, block ?? code));
    else if (link) {
      nodes.push(h('a', { href: link, target: '_blank', rel: 'noopener noreferrer', class: 'text-primary underline break-all' }, link));
    } else if (bold) nodes.push(h('strong', render(bold)));
    else if (italic) nodes.push(h('em', render(italic)));
    else if (strike) nodes.push(h('s', render(strike)));
  }
  nodes.push(text.slice(end));

  return nodes;
}

const WhatsappText: FunctionalComponent<{ text: string }> = ({ text }) =>
  h('span', { class: 'whitespace-pre-wrap [overflow-wrap:anywhere]' }, render(text));
WhatsappText.props = ['text'];

export default WhatsappText;
