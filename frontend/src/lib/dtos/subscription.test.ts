import { test, describe } from "vitest";
import { resolveSubscriberForm } from "../../hooks/subscription-form";
import { Subscription } from "../../api";
import {
  FlowsMapperImpl,
  SubscriptionMapperImpl,
  SubscriptionDTO,
  defaultSubscriptionDTO,
  flowRulesDTOSchema,
  defaultFlowRule,
} from "./subscription";
import assert from "node:assert";

const defaultSubscription = (): Subscription => ({
  userNumber: 1,
  plmnID: "20893",
  ueId: "imsi-208930000000001",
  AuthenticationSubscription: {
    authenticationMethod: "5G_AKA",
    sequenceNumber: "000000000023",
    authenticationManagementField: "8000",
    permanentKey: {
      permanentKeyValue: "8baf473f2f8fd09487cccbd7097c6862",
      encryptionKey: 0,
      encryptionAlgorithm: 0,
    },
    milenage: {
      op: {
        opValue: "",
        encryptionKey: 0,
        encryptionAlgorithm: 0,
      },
    },
    opc: {
      opcValue: "8e27b6af0e692e750f32667a3b14605d",
      encryptionKey: 0,
      encryptionAlgorithm: 0,
    },
  },
  AccessAndMobilitySubscriptionData: {
    gpsis: ["msisdn-"],
    subscribedUeAmbr: {
      uplink: "1 Gbps",
      downlink: "2 Gbps",
    },
    nssai: {
      defaultSingleNssais: [
        {
          sst: 1,
          sd: "010203",
        },
      ],
      singleNssais: [
        {
          sst: 1,
          sd: "112233",
        },
      ],
    },
  },
  SessionManagementSubscriptionData: [
    {
      singleNssai: {
        sst: 1,
        sd: "010203",
      },
      dnnConfigurations: {
        internet: {
          pduSessionTypes: {
            defaultSessionType: "IPV4",
            allowedSessionTypes: ["IPV4"],
          },
          sscModes: {
            defaultSscMode: "SSC_MODE_1",
            allowedSscModes: ["SSC_MODE_2", "SSC_MODE_3"],
          },
          "5gQosProfile": {
            "5qi": 9,
            arp: {
              priorityLevel: 8,
              preemptCap: "",
              preemptVuln: "",
            },
            priorityLevel: 8,
          },
          sessionAmbr: {
            uplink: "1000 Mbps",
            downlink: "1000 Mbps",
          },
          staticIpAddress: [],
        },
      },
    },
    {
      singleNssai: {
        sst: 1,
        sd: "112233",
      },
      dnnConfigurations: {
        internet: {
          pduSessionTypes: {
            defaultSessionType: "IPV4",
            allowedSessionTypes: ["IPV4"],
          },
          sscModes: {
            defaultSscMode: "SSC_MODE_1",
            allowedSscModes: ["SSC_MODE_2", "SSC_MODE_3"],
          },
          "5gQosProfile": {
            "5qi": 8,
            arp: {
              priorityLevel: 8,
              preemptCap: "",
              preemptVuln: "",
            },
            priorityLevel: 8,
          },
          sessionAmbr: {
            uplink: "1000 Mbps",
            downlink: "1000 Mbps",
          },
          staticIpAddress: [],
        },
      },
    },
  ],
  SmfSelectionSubscriptionData: {
    subscribedSnssaiInfos: {
      "01010203": {
        dnnInfos: [
          {
            dnn: "internet",
          },
        ],
      },
      "01112233": {
        dnnInfos: [
          {
            dnn: "internet",
          },
        ],
      },
    },
  },
  AmPolicyData: {
    subscCats: ["free5gc"],
  },
  SmPolicyData: {
    smPolicySnssaiData: {
      "1-010203": {
        snssai: {
          sst: 1,
          sd: "010203",
        },
        smPolicyDnnData: {
          internet: {
            dnn: "internet",
          },
        },
      },
      "1-112233": {
        snssai: {
          sst: 1,
          sd: "112233",
        },
        smPolicyDnnData: {
          internet: {
            dnn: "internet",
          },
        },
      },
    },
  },
  FlowRules: [
    {
      filter: "1.1.1.1/32",
      flowDirection: "BIDIRECTIONAL",
      precedence: 128,
      snssai: "01010203",
      dnn: "internet",
      qosRef: 1,
      chargingRequired: true,
    },
    {
      filter: "1.1.1.1/32",
      flowDirection: "BIDIRECTIONAL",
      precedence: 127,
      snssai: "01112233",
      dnn: "internet",
      qosRef: 2,
      chargingRequired: true,
    },
  ],
  QosFlows: [
    {
      snssai: "01010203",
      dnn: "internet",
      qosRef: 1,
      "5qi": 8,
      mbrUL: "208 Mbps",
      mbrDL: "208 Mbps",
      gbrUL: "108 Mbps",
      gbrDL: "108 Mbps",
    },
    {
      snssai: "01112233",
      dnn: "internet",
      qosRef: 2,
      "5qi": 7,
      mbrUL: "407 Mbps",
      mbrDL: "407 Mbps",
      gbrUL: "207 Mbps",
      gbrDL: "207 Mbps",
    },
  ],
  ChargingDatas: [
    {
      snssai: "01010203",
      dnn: "",
      filter: "",
      chargingMethod: "Offline",
      quota: "100000",
      unitCost: "1",
    },
    {
      snssai: "01010203",
      dnn: "internet",
      qosRef: 1,
      filter: "1.1.1.1/32",
      chargingMethod: "Offline",
      quota: "100000",
      unitCost: "1",
    },
    {
      snssai: "01112233",
      dnn: "",
      filter: "",
      chargingMethod: "Online",
      quota: "100000",
      unitCost: "1",
    },
    {
      snssai: "01112233",
      dnn: "internet",
      qosRef: 2,
      filter: "1.1.1.1/32",
      chargingMethod: "Online",
      quota: "5000",
      unitCost: "1",
    },
  ],
});

describe("SubscriptionDTO", ({ extend }) => {
  describe("default subscription", () => {
    test("build", ({ expect }) => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromDto(defaultSubscriptionDTO());
      assert.deepEqual(JSON.parse(JSON.stringify(subscription)), defaultSubscription());
    });

    test("parse", ({ expect }) => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromSubscription(defaultSubscription());
      assert.deepEqual(JSON.parse(JSON.stringify(subscription)), defaultSubscriptionDTO());
    });
  });

  describe("subscription with up security", () => {
    const subscriptionWithUpSecurity: Subscription = defaultSubscription();
    subscriptionWithUpSecurity.SessionManagementSubscriptionData[0].dnnConfigurations![
      "internet"
    ].upSecurity = {
      upIntegr: "1 Gbps",
      upConfid: "2 Gbps",
    };

    const subscriptionWithUpSecurityDTO: SubscriptionDTO = defaultSubscriptionDTO();
    subscriptionWithUpSecurityDTO.SnssaiConfigurations[0].dnnConfigurations["internet"].upSecurity =
      {
        upIntegr: "1 Gbps",
        upConfid: "2 Gbps",
      };

    test("build", ({ expect }) => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromDto(subscriptionWithUpSecurityDTO);
      expect(subscription).toEqual(subscriptionWithUpSecurity);
    });

    test("parse", () => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromSubscription(subscriptionWithUpSecurity);
      assert.deepEqual(
        JSON.parse(JSON.stringify(subscription)),
        JSON.parse(JSON.stringify(subscriptionWithUpSecurityDTO)),
      );
    });
  });

  describe("OPc subscription", () => {
    const subscriptionWithUpSecurity: Subscription = defaultSubscription();
    subscriptionWithUpSecurity.AuthenticationSubscription.milenage!.op!.opValue = "";
    subscriptionWithUpSecurity.AuthenticationSubscription!.opc!.opcValue =
      "8e27b6af0e692e750f32667a3b14605d";

    const subscriptionWithUpSecurityDTO: SubscriptionDTO = defaultSubscriptionDTO();
    subscriptionWithUpSecurityDTO.auth.operatorCodeType = "OPc";
    subscriptionWithUpSecurityDTO.auth.operatorCode = "8e27b6af0e692e750f32667a3b14605d";

    test("build", () => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromDto(subscriptionWithUpSecurityDTO);
      assert.deepEqual(
        JSON.parse(JSON.stringify(subscription)),
        JSON.parse(JSON.stringify(subscriptionWithUpSecurity)),
      );
    });

    test("parse", () => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromSubscription(subscriptionWithUpSecurity);
      assert.deepEqual(
        JSON.parse(JSON.stringify(subscription)),
        JSON.parse(JSON.stringify(subscriptionWithUpSecurityDTO)),
      );
    });
  });

  describe("OP subscription", () => {
    const subscriptionWithUpSecurity: Subscription = defaultSubscription();
    subscriptionWithUpSecurity.AuthenticationSubscription.milenage!.op!.opValue =
      "8baf473f2f8fd09487cccbd7097c6862";
    subscriptionWithUpSecurity.AuthenticationSubscription!.opc!.opcValue = "";

    const subscriptionWithUpSecurityDTO: SubscriptionDTO = defaultSubscriptionDTO();
    subscriptionWithUpSecurityDTO.auth.operatorCodeType = "OP";
    subscriptionWithUpSecurityDTO.auth.operatorCode = "8baf473f2f8fd09487cccbd7097c6862";

    test("build", () => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromDto(subscriptionWithUpSecurityDTO);
      assert.deepEqual(
        JSON.parse(JSON.stringify(subscription)),
        JSON.parse(JSON.stringify(subscriptionWithUpSecurity)),
      );
    });

    test("parse", () => {
      const subscriptionBuilder = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const subscription = subscriptionBuilder.mapFromSubscription(subscriptionWithUpSecurity);
      assert.deepEqual(
        JSON.parse(JSON.stringify(subscription)),
        JSON.parse(JSON.stringify(subscriptionWithUpSecurityDTO)),
      );
    });
  });
});

describe("flow rule direction", () => {
  test("preserves all configured directions through form and API mappings", () => {
    for (const direction of ["DOWNLINK", "UPLINK", "BIDIRECTIONAL"] as const) {
      const dto = defaultSubscriptionDTO();
      dto.SnssaiConfigurations[0].dnnConfigurations.internet.flowRules[0].flowDirection = direction;
      const mapper = new SubscriptionMapperImpl(new FlowsMapperImpl());
      const api = mapper.mapFromDto(dto);
      assert.equal(api.FlowRules[0].flowDirection, direction);
      const roundTrip = mapper.mapFromSubscription(api);
      assert.equal(roundTrip.SnssaiConfigurations[0].dnnConfigurations.internet.flowRules[0].flowDirection, direction);
      delete api.FlowRules[0].flowDirection;
      const legacy = mapper.mapFromSubscription(api);
      assert.equal(legacy.SnssaiConfigurations[0].dnnConfigurations.internet.flowRules[0].flowDirection, "BIDIRECTIONAL");
    }
  });

  test("defaults legacy input and rejects invalid directions", () => {
    const legacy = defaultFlowRule();
    delete legacy.flowDirection;
    assert.equal(flowRulesDTOSchema.parse(legacy).flowDirection, "BIDIRECTIONAL");
    assert.equal(flowRulesDTOSchema.safeParse({ ...legacy, flowDirection: "BOTH" }).success, false);
  });
});

describe("SM policy S-NSSAI map keys", () => {
  for (const [sst, sd, expected] of [
    [1, "010203", "1-010203"],
    [10, "010203", "10-010203"],
    [222, "00007B", "222-00007b"],
    [1, "", "1"],
  ] as const) {
    test(`${sst}/${sd}`, () => {
      const dto = defaultSubscriptionDTO();
      dto.SnssaiConfigurations = [{ ...dto.SnssaiConfigurations[0], sst, sd }];
      const mapped = new SubscriptionMapperImpl(new FlowsMapperImpl()).mapFromDto(dto);
      assert.deepStrictEqual(Object.keys(mapped.SmPolicyData.smPolicySnssaiData!), [expected]);
      // This change must not alter the other internal identifiers.
      assert.strictEqual(mapped.FlowRules[0].snssai, sst.toString().padStart(2, "0") + sd);
      assert.deepStrictEqual(
        Object.keys(mapped.SmfSelectionSubscriptionData.subscribedSnssaiInfos!),
        [sst.toString().padStart(2, "0") + sd],
      );
    });
  }
});


test("subscriber charging choices survive the API round trip", ({ expect }) => {
  const subscription = defaultSubscription();
  const [required, free] = subscription.FlowRules;
  free.chargingRequired = false;
  // A remaining template must not change an explicit "Do not charge" selection.

  const mapper = new SubscriptionMapperImpl(new FlowsMapperImpl());
  const dto = mapper.mapFromSubscription(subscription);
  const result = mapper.mapFromDto(dto);

  expect(result.FlowRules.map((flow) => flow.chargingRequired)).toEqual([true, false]);
  expect(result.ChargingDatas.find((data) => data.qosRef === free.qosRef)).toBeUndefined();
  expect(result.ChargingDatas.find((data) => data.qosRef === required.qosRef)).toEqual(
    subscription.ChargingDatas.find((data) => data.qosRef === required.qosRef),
  );
});

test("editing a legacy flow without a template preserves that choice", ({ expect }) => {
  const subscription = defaultSubscription();
  const [legacy] = subscription.FlowRules;
  delete legacy.chargingRequired;
  subscription.ChargingDatas = subscription.ChargingDatas.filter((data) => data.qosRef !== legacy.qosRef);

  const mapper = new SubscriptionMapperImpl(new FlowsMapperImpl());
  const dto = mapper.mapFromSubscription(subscription);
  const flow = dto.SnssaiConfigurations[0].dnnConfigurations.internet.flowRules[0];

  expect(flow.chargingData.chargingMethod).toBe("None");

  const result = mapper.mapFromDto(dto);
  expect(result.FlowRules[0].chargingRequired).toBe(false);
  expect(result.ChargingDatas.find((data) => data.qosRef === legacy.qosRef)).toBeUndefined();
});

test("missing required charging method is reported by the subscriber form resolver", async ({ expect }) => {
  const subscription = defaultSubscription();
  const [required] = subscription.FlowRules;
  subscription.ChargingDatas = subscription.ChargingDatas.filter((data) => data.qosRef !== required.qosRef);
  const mapper = new SubscriptionMapperImpl(new FlowsMapperImpl());
  const dto = mapper.mapFromSubscription(subscription);
  const flow = dto.SnssaiConfigurations[0].dnnConfigurations.internet.flowRules[0];
  expect(flow.chargingData.chargingMethod).toBe("");

  const result = await resolveSubscriberForm(dto, undefined, {
    fields: {},
    shouldUseNativeValidation: false,
  });

  expect(result.errors).toMatchObject({
    SnssaiConfigurations: {
      0: {
        dnnConfigurations: {
          internet: {
            flowRules: {
              0: { chargingData: { chargingMethod: { message: "Select a charging method for this flow" } } },
            },
          },
        },
      },
    },
  });
  flow.chargingData.chargingMethod = "None";
  const accepted = await resolveSubscriberForm(dto, undefined, { fields: {}, shouldUseNativeValidation: false });
  expect(accepted.errors).toEqual({});
});


test("editing a legacy flow with a template keeps its method and marks it as required", ({ expect }) => {
  const subscription = defaultSubscription();
  const [legacy] = subscription.FlowRules;
  delete legacy.chargingRequired;

  const mapper = new SubscriptionMapperImpl(new FlowsMapperImpl());
  const result = mapper.mapFromDto(mapper.mapFromSubscription(subscription));
  expect(result.FlowRules[0].chargingRequired).toBe(true);
  expect(result.ChargingDatas.find((data) => data.qosRef === legacy.qosRef)).toEqual(
    subscription.ChargingDatas.find((data) => data.qosRef === legacy.qosRef),
  );
});
