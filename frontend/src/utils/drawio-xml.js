function extractDrawIoXml(content) {
  const trimmed = String(content || '').trim();
  const openingTag = /<mxfile(?:\s|>)/.exec(trimmed);
  if (!openingTag || openingTag.index === undefined) {
    return null;
  }
  const closingTag = '</mxfile>';
  const end = trimmed.lastIndexOf(closingTag);
  if (end < openingTag.index) {
    return null;
  }
  const xml = trimmed.slice(openingTag.index, end + closingTag.length);
  if (typeof DOMParser === 'undefined') {
    return xml;
  }
  const document = new DOMParser().parseFromString(xml, 'application/xml');
  if (document.querySelector('parsererror') || document.documentElement?.nodeName !== 'mxfile') {
    return null;
  }
  return xml;
}

module.exports = { extractDrawIoXml };
