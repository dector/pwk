if (typeof FinalizationRegistry === "undefined") {
  // The text-chat guest does not need the regexp cache's finalizers.
  globalThis.FinalizationRegistry = class { register() {} };
}
if (typeof FormData === "undefined") {
  globalThis.FormData = class { constructor() { throw new Error("multipart is not supported"); } };
}
const log = (...args) => hostLog(args.map(String).join(" "));
globalThis.console = { warn: log, error: log, log, info: log, debug: () => {} };
globalThis.crypto = {
  getRandomValues(array) {
    if (!(array instanceof Uint8Array || array instanceof Uint32Array)) {
      throw new TypeError("expected Uint8Array or Uint32Array");
    }
    const bytes = new Uint8Array(array.buffer, array.byteOffset, array.byteLength);
    const hex = hostRandomHex(bytes.length);
    for (let i = 0; i < bytes.length; i++) bytes[i] = parseInt(hex.slice(i*2, i*2+2), 16);
    return array;
  },
  randomUUID() {
    const hex = hostRandomHex(16);
    // Set the version nibble to 4 and the RFC 4122 variant bits to 10.
    const variant = (parseInt(hex[16], 16) & 0x3) | 0x8;
    return hex.slice(0, 8) + "-" + hex.slice(8, 12) + "-4" + hex.slice(13, 16)
      + "-" + variant.toString(16) + hex.slice(17, 20) + "-" + hex.slice(20);
  }
};
