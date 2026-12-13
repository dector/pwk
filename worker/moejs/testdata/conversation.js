import { createModels } from "@earendil-works/pi-ai/models";
import { Harness, MemoryStorage, createRegistry } from "@earendil-works/pi-durable";
import { bindHarness } from "../../durable/adapter.js";

export const call = bindHarness(context => Harness.open(new MemoryStorage(), {
  models: createModels(),
  registry: createRegistry(),
}, context));
