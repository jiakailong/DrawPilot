import assert from 'node:assert/strict';
import test from 'node:test';
import drawIoXml from '../src/utils/drawio-xml.js';

const { extractDrawIoXml } = drawIoXml;
const xml = '<mxfile><diagram id="diagram-1" name="Page-1"><mxGraphModel><root/></mxGraphModel></diagram></mxfile>';

test('extractDrawIoXml strips Markdown and explanatory text around an mxfile document', () => {
  assert.equal(extractDrawIoXml(`生成结果：\n\`\`\`xml\n${xml}\n\`\`\``), xml);
});

test('extractDrawIoXml rejects XML fragments without an mxfile root', () => {
  assert.equal(extractDrawIoXml('说明文字\n<diagram>fragment</diagram>'), null);
});
