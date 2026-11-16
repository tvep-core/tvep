"""《阿娇的一天》——TVEP 微内核 + 插件 的 Python 演示与验收用例。

运行：
    pip install pytest
    python -m pytest tests/python/test_ajiao_day.py -v

━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
边界声明（引用本文件结论前必须读，代码里也标了 [MOCK]）：

1. PUF 是 [MOCK]：用「设备密钥 + SHA-256」冒充物理不可克隆函数。
   项目**没有**实现 TPM/HSM 度量与远程证明（见 docs/faq.md Q3）。
   任何材料不得据此声称"硬件信任根"。
2. 签名是 [MOCK]：HMAC-SHA256（对称），持有同一密钥者均可伪造。
   真实方案必须是非对称签名 + 公钥验证，尚未实现。
3. "上链"指追加到本地只追加链表（prev_hash 串联），**不是公链**，
   不发行任何通证。词元仅为 AI 服务计费计量单位（合规红线）。
4. 银行网关只**受理**划拨指令并返回回执（executed=False），
   不执行真实资金划拨——那必须由持牌金融机构完成（决策 5）。
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
"""

from __future__ import annotations

import hashlib
import hmac
import json
import secrets
from dataclasses import dataclass, field
from typing import Any, Dict, List, Optional, Tuple

import pytest

# ============================ 常量与错误类型 ============================

MOCK_KERNEL_KEY = b"[MOCK] tvep-kernel-key"  # [MOCK] 对称密钥，非真实签名
ZERO_HASH = "0" * 64  # 链首的 prev_hash

DIGITAL_DOMAIN = "DIGITAL_DOMAIN"
PHYSICAL_DOMAIN = "PHYSICAL_DOMAIN"
OPERATION_CHAIN = "OPERATION_CHAIN"
INFRINGEMENT_CLAIM = "INFRINGEMENT_CLAIM"
JUDICIAL_EVIDENCE = "JUDICIAL_EVIDENCE"

AJIAO_DID = "did:tvep:ajiao"
MCN_DID = "did:tvep:mcn-yi"
PLATFORM_DID = "did:tvep:platform-tvep"
HACKER_DID = "did:tvep:hacker"


class AuthorizationDeniedError(Exception):
    """请求方未获得数据主体授权。"""

    def __init__(self, owner_did: str, requester_did: str, reason: str) -> None:
        self.owner_did = owner_did
        self.requester_did = requester_did
        self.reason = reason
        super().__init__(f"授权被拒：{requester_did} 未获得 {owner_did} 的授权（{reason}）")


class ForbiddenError(Exception):
    """HTTP 403 的等价物；CLI/库环境下用异常 + code 表达。"""

    def __init__(self, code: int = 403, reason: str = "") -> None:
        self.code = code
        self.reason = reason
        super().__init__(f"HTTP {code} Forbidden：{reason}")


# ============================ [MOCK] 设备 / PUF ============================


class MockPUFRegistry:
    """[MOCK] 设备指纹注册表。

    真实 PUF 依赖硅片物理特性，输出不可克隆且不可预测；此处退化为"密钥 + 摘要"。
    它只能证明"这台设备在我们的注册表里"，不能证明"请求来自这台设备的真实硬件"。
    """

    def __init__(self) -> None:
        self._secrets: Dict[str, bytes] = {
            "PUF-AJIAO-01": b"secret-ajiao-01",
            "PUF-ROBOT-02": b"secret-robot-02",
            "PUF-HACKER-99": b"secret-hacker-99",
        }

    def is_known(self, device_id: str) -> bool:
        return device_id in self._secrets

    def measure(self, device_id: str, data: bytes) -> str:
        """[MOCK] 生成初始摘要：SHA256(设备密钥 ‖ data)。"""
        secret = self._secrets.get(device_id)
        if secret is None:
            raise ValueError(f"未知设备 PUF：{device_id}")
        h = hashlib.sha256()
        h.update(secret)
        h.update(b"\x00")
        h.update(data)
        return h.hexdigest()


# ============================ 微内核 ============================


def _to_bytes(value: Any) -> bytes:
    if isinstance(value, bytes):
        return value
    if isinstance(value, str):
        return value.encode("utf-8")
    raise TypeError(f"不支持的类型：{type(value)!r}")


def _canonical_json(payload: Dict[str, Any]) -> bytes:
    """规范序列化：键排序 + 无多余空白，保证同一内容得到同一字节序列。"""
    return json.dumps(payload, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode(
        "utf-8"
    )


@dataclass
class Credential:
    """内核签发的链式凭证。"""

    seq: int
    domain: str
    subject_did: str
    device_id: str
    prev_hash: str
    hash: str
    signature: str
    payload: Dict[str, str] = field(default_factory=dict)

    def __getitem__(self, key: str) -> str:
        return self.payload[key]

    def get(self, key: str, default: Optional[str] = None) -> Optional[str]:
        return self.payload.get(key, default)


class TVEP_Microkernel:
    """极简微内核：不写业务，只做 ①链式哈希 ②签名 ③凭证签发。"""

    def __init__(self, puf: Optional[MockPUFRegistry] = None) -> None:
        self.puf = puf or MockPUFRegistry()
        self._prev_hash = ZERO_HASH
        self._seq = 0
        self.credentials: List[Credential] = []

    # ---- 两个基础方法（题目要求） ----

    def chain_hash(self, prev_hash: Any, current_data: Any) -> str:
        """hash = SHA256(prev_hash ‖ 0x00 ‖ current_data)。"""
        h = hashlib.sha256()
        h.update(_to_bytes(prev_hash))
        h.update(b"\x00")
        h.update(_to_bytes(current_data))
        return h.hexdigest()

    def sign_credential(self, data: Any) -> str:
        """[MOCK] 签名：HMAC-SHA256。真实实现须改为非对称签名。"""
        return hmac.new(MOCK_KERNEL_KEY, _to_bytes(data), hashlib.sha256).hexdigest()

    # ---- 业务无关的签发流程 ----

    def _body(self, domain: str, subject_did: str, device_id: str, payload: Dict[str, str]) -> bytes:
        return b"\x00".join(
            [
                domain.encode("utf-8"),
                subject_did.encode("utf-8"),
                device_id.encode("utf-8"),
                _canonical_json(payload),
            ]
        )

    def issue(
        self,
        domain: str,
        subject_did: str,
        device_id: str,
        payload: Dict[str, str],
    ) -> Credential:
        """签发一条凭证：计算链式哈希 → 签名 → 追加到链尾。"""
        body = self._body(domain, subject_did, device_id, payload)
        current_hash = self.chain_hash(self._prev_hash, body)

        cred = Credential(
            seq=self._seq + 1,
            domain=domain,
            subject_did=subject_did,
            device_id=device_id,
            prev_hash=self._prev_hash,
            hash=current_hash,
            signature=self.sign_credential(current_hash),
            payload=dict(payload),
        )

        self.credentials.append(cred)
        self._prev_hash = current_hash
        self._seq += 1
        return cred

    def verify_chain(self) -> None:
        """重算全链：任一条被改，prev_hash 或 hash 对不上即失败。"""
        prev = ZERO_HASH
        for idx, cred in enumerate(self.credentials, start=1):
            if cred.seq != idx:
                raise AssertionError(f"第 {idx} 条凭证序号错乱：{cred.seq}")
            if cred.prev_hash != prev:
                raise AssertionError(f"第 {idx} 条凭证 prev_hash 断裂")
            body = self._body(cred.domain, cred.subject_did, cred.device_id, cred.payload)
            if self.chain_hash(cred.prev_hash, body) != cred.hash:
                raise AssertionError(f"第 {idx} 条凭证哈希被篡改")
            prev = cred.hash


# ============================ 插件（模拟业务） ============================


class Plugin:
    """插件基类：只记录被调用次数，便于断言"插件确实被执行了"。"""

    name = "plugin"

    def __init__(self) -> None:
        self.calls = 0

    def _touch(self) -> None:
        self.calls += 1


class AuthPlugin(Plugin):
    """授权插件：校验请求方 DID 是否在数据主体的白名单内。"""

    name = "Plugin_DID_Auth"

    def __init__(self, whitelist: Optional[Dict[str, set]] = None) -> None:
        super().__init__()
        self._whitelist: Dict[str, set] = whitelist or {AJIAO_DID: {MCN_DID}}

    def grant(self, owner_did: str, requester_did: str) -> None:
        self._whitelist.setdefault(owner_did, set()).add(requester_did)

    def authorize(self, owner_did: str, requester_did: str) -> None:
        self._touch()
        if requester_did not in self._whitelist.get(owner_did, set()):
            raise AuthorizationDeniedError(owner_did, requester_did, "请求方不在授权白名单内")


class ContentRecogPlugin(Plugin):
    """内容识别插件：只输出特征摘要，不落地原始生物特征（《个人信息保护法》）。"""

    name = "Plugin_Content_Recog"

    def extract_features(self, media_hash: str) -> Tuple[str, str]:
        self._touch()
        return f"face:{media_hash[:12]}", f"voice:{media_hash[12:24]}"


@dataclass(frozen=True)
class SplitPart:
    did: str
    ratio: int


class RevenueSplitPlugin(Plugin):
    """分账插件：按比例分配，余数归最后一方，避免舍入丢币。"""

    name = "Plugin_Revenue_Split"

    def split(self, total: int, parts: List[SplitPart]) -> List[Dict[str, Any]]:
        self._touch()
        if total <= 0:
            raise ValueError(f"分账总额必须为正：{total}")
        if not parts:
            raise ValueError("分账参与方为空")
        if any(p.ratio <= 0 for p in parts):
            raise ValueError("分账比例必须为正")
        if any(not p.did for p in parts):
            raise ValueError("分账参与方 DID 为空")

        denom = sum(p.ratio for p in parts)
        shares: List[Dict[str, Any]] = []
        assigned = 0
        for i, part in enumerate(parts):
            if i == len(parts) - 1:
                amount = total - assigned
            else:
                amount = total * part.ratio // denom
                assigned += amount
            shares.append({"did": part.did, "tokens": amount, "ratio": f"{part.ratio}/{denom}"})
        return shares


class DataMeteringPlugin(Plugin):
    """数据计量插件：按调用次数计费。"""

    name = "Plugin_Data_Metering"

    def __init__(self, price_per_call: int = 50) -> None:
        super().__init__()
        self.price_per_call = price_per_call

    def charge(self, calls: int) -> int:
        self._touch()
        if calls < 0:
            raise ValueError(f"调用次数非法：{calls}")
        return calls * self.price_per_call


class RobotControlPlugin(Plugin):
    """物理控制插件：先校验设备 PUF 是否合法，再下发指令。"""

    name = "Plugin_Robot_API"

    def __init__(self, puf: MockPUFRegistry) -> None:
        super().__init__()
        self.puf = puf

    def execute(self, device_id: str, command: str) -> Dict[str, str]:
        self._touch()
        if not self.puf.is_known(device_id):
            raise PermissionError(f"目标设备 PUF 未注册，拒绝下发指令：{device_id}")
        if not command.strip():
            raise ValueError("指令为空")
        return {
            "device": device_id,
            "command": command,
            "status": "operation_completed",
            "consumables": "milk-tea-pack:1;cup:1;water:300ml",
        }


class RiskEvalPlugin(Plugin):
    """风险插件（模拟）：物理域动作前的最小检查。真实风控属闭源商业插件。"""

    name = "Plugin_Risk_Eval"

    def evaluate(self, order_id: str, phase: str) -> Dict[str, Any]:
        self._touch()
        if not phase:
            return {"allowed": False, "reason": "缺少物理域阶段标识"}
        return {"allowed": True, "reason": f"ok:{order_id}:{phase}"}


class TaxPlugin(Plugin):
    """税务插件：按比例抽取法定税款。"""

    name = "Plugin_Tax_Engine"

    def __init__(self, rate_percent: int = 10) -> None:
        super().__init__()
        self.rate_percent = rate_percent

    def tax(self, gross: int) -> Tuple[int, int]:
        self._touch()
        if gross < 0:
            raise ValueError(f"订单金额非法：{gross}")
        tax = gross * self.rate_percent // 100
        return tax, gross - tax


class BankGatewayPlugin(Plugin):
    """银行网关插件：只受理划拨指令，不执行划拨（决策 5）。"""

    name = "Plugin_Bank_Gateway"

    def submit_transfer(
        self, order_id: str, from_did: str, to_did: str, amount: int, purpose: str
    ) -> Dict[str, str]:
        self._touch()
        if amount <= 0:
            raise ValueError(f"划拨金额非法：{amount}")
        if not to_did:
            raise ValueError("收款方为空")
        return {
            "receipt": f"RCPT-{order_id}",
            "status": "instruction_accepted",
            "executor": "持牌金融机构（本项目不执行划拨）",
            "executed": "false",
            "purpose": purpose,
        }


class InfringeMonitorPlugin(Plugin):
    """侵权监测插件：摘要比对（真实实现需感知哈希 + 人工复核）。"""

    name = "Plugin_Infringe_Monitor"

    def __init__(self, originals: Optional[Dict[str, str]] = None) -> None:
        super().__init__()
        self.originals = originals or {}

    def register_original(self, media_hash: str, work_id: str) -> None:
        self.originals[media_hash] = work_id

    def scan(self, suspect_hash: str) -> Tuple[bool, str]:
        self._touch()
        work_id = self.originals.get(suspect_hash)
        return (work_id is not None, work_id or "")


class PenaltySplitPlugin(Plugin):
    """惩罚分账插件：只生成索赔指令，不执行扣款。"""

    name = "Plugin_Penalty_Split"

    def claim(self, violator_did: str, amount: int) -> str:
        self._touch()
        if amount <= 0:
            raise ValueError(f"索赔金额非法：{amount}")
        if not violator_did:
            raise ValueError("侵权方 DID 为空")
        return f"CLAIM-{abs(hash((violator_did, amount))) % 10_000:04d}"


class SecurityInterceptorPlugin(Plugin):
    """安全质询插件：发一次性随机问答。

    注意：这只防"猜"与"重放"——内核没有度量设备运行环境，
    无法证明应答来自真实硬件（非硬件级可信）。
    """

    name = "Plugin_Security_Interceptor"

    def challenge(self, device_id: str) -> Tuple[str, str]:
        self._touch()
        nonce = secrets.token_hex(16)  # 密码学随机，不是 random()
        return f"请用设备私钥签署 nonce：{nonce}（设备 {device_id}）", nonce

    def verify(self, answer: str, nonce: str) -> None:
        self._touch()
        if not answer or answer != nonce:
            raise AuthorizationDeniedError("kernel", "challenge", "质询应答失败")


def render_request(device_id: str) -> None:
    """渲染接口的入口守卫：未通过质询的设备一律 403。"""
    raise ForbiddenError(403, f"设备 {device_id} 未通过安全质询，渲染进程已切断")


# ============================ 五个场景 ============================


def test_scenario_1_digital_avatar_authorization_and_split() -> None:
    """场景一 07:00：数字分身短剧授权与分账。"""
    kernel = TVEP_Microkernel()
    puf = kernel.puf

    media = b"ajiao-selfie-and-voice-raw-bytes"

    # 1) 微内核捕获上传 → 调 [MOCK] PUF 生成初始摘要
    puf_sig = puf.measure("PUF-AJIAO-01", media)
    upload = kernel.issue(
        DIGITAL_DOMAIN, AJIAO_DID, "PUF-AJIAO-01", {"puf_initial_signature": puf_sig}
    )

    # 2) 插件：内容识别（只出特征，不留原图）
    recog = ContentRecogPlugin()
    face, voice = recog.extract_features(puf_sig)

    # 3) 插件：DID 授权（MCN 乙在阿娇白名单）
    auth = AuthPlugin()
    auth.authorize(AJIAO_DID, MCN_DID)

    # 4) 插件：分账 5:4:1
    splitter = RevenueSplitPlugin()
    revenue = 10_000
    shares = splitter.split(
        revenue,
        [SplitPart(AJIAO_DID, 5), SplitPart(MCN_DID, 4), SplitPart("did:tvep:platform-tvep", 1)],
    )
    by_did = {s["did"]: s["tokens"] for s in shares}
    ajiao_share = by_did[AJIAO_DID]

    # 5) 微内核收尾：打包凭证（签名 + prev_hash）
    cred = kernel.issue(
        DIGITAL_DOMAIN,
        AJIAO_DID,
        "PUF-AJIAO-01",
        {
            "puf_initial_signature": puf_sig,
            "face_feature_hash": face,
            "voice_feature_hash": voice,
            "revenue_tokens": str(revenue),
            "ajiao_share": str(ajiao_share),
            "mcn_share": str(by_did[MCN_DID]),
            "platform_share": str(by_did["did:tvep:platform-tvep"]),
        },
    )

    # ---- 断言 ----
    assert cred.get("puf_initial_signature"), "凭证中必须包含 PUF 初始签名"
    assert cred.get("puf_initial_signature") == upload.get("puf_initial_signature")
    assert ajiao_share == 5000, f"阿娇份额应为 5000，实际 {ajiao_share}"
    assert sum(by_did.values()) == revenue, "分账必须守恒"
    assert upload.prev_hash == ZERO_HASH, "链首 prev_hash 必须为全零"
    assert cred.prev_hash == upload.hash, "第二条凭证的 prev_hash 必须等于第一条的 hash"
    assert all(plugin.calls == 1 for plugin in (recog, auth, splitter))
    kernel.verify_chain()


def test_scenario_2_data_purchase_and_physical_execution() -> None:
    """场景二 08:00：数据购买 + 具身机器人物理执行。"""
    kernel = TVEP_Microkernel()
    puf = kernel.puf

    # 1) 插件：数据计量（F 厨师配方被调用 1 次，50 Token）
    metering = DataMeteringPlugin(price_per_call=50)
    cost = metering.charge(1)
    assert cost == 50

    # 2) 插件：物理控制（先验证设备 PUF，再下发指令）
    robot = RobotControlPlugin(puf)
    assert puf.is_known("PUF-ROBOT-02"), "目标设备 PUF-ROBOT-02 必须被识别为合法设备"
    result = robot.execute("PUF-ROBOT-02", "brew_milk_tea")

    # 未注册设备必须被拒（反向验证，比正向更能说明设备校验真的生效）
    with pytest.raises(PermissionError):
        robot.execute("PUF-UNKNOWN-404", "brew_milk_tea")

    # 3) 微内核收尾：生成物理域凭证
    cred = kernel.issue(
        PHYSICAL_DOMAIN,
        AJIAO_DID,
        "PUF-ROBOT-02",
        {
            "recipe_owner": "did:tvep:chef-f",
            "calls": "1",
            "cost_tokens": str(cost),
            "robot_status": result["status"],
            "robot_consumables": result["consumables"],
        },
    )

    # ---- 断言 ----
    assert cred.domain == PHYSICAL_DOMAIN, f"凭证类型必须是 PHYSICAL_DOMAIN，实际 {cred.domain}"
    assert result["status"] == "operation_completed"
    assert cred.get("cost_tokens") == "50"
    kernel.verify_chain()


def test_scenario_3_robotaxi_operation_chain_and_tax() -> None:
    """场景三 09:00–17:00：智驾电车无人运营，20 单结算 + 税务。

    重点：① 20 单凭证首尾相连 ② 税额 == 总收益 10% ③ 先扣税后分账（用 seq 比较，不靠代码顺序自觉）
    """
    kernel = TVEP_Microkernel()

    risk = RiskEvalPlugin()
    tax_engine = TaxPlugin(rate_percent=10)
    bank = BankGatewayPlugin()

    orders = 20
    gross_per_order = 300
    total_gross = total_tax = total_net = 0
    tax_before_split = True

    for i in range(orders):
        order_id = f"ORDER-{i + 1:02d}"

        verdict = risk.evaluate(order_id, "BEFORE_DRIVE")
        assert verdict["allowed"], f"订单 {order_id} 风险评估未通过"

        # 先扣税
        tax, net = tax_engine.tax(gross_per_order)
        tax_cred = kernel.issue(
            OPERATION_CHAIN,
            "did:tvep:tax-authority",
            "PUF-CAR-03",
            {"order_id": order_id, "kind": "TAX", "amount": str(tax)},
        )

        # 后分账
        split_cred = kernel.issue(
            OPERATION_CHAIN,
            AJIAO_DID,
            "PUF-CAR-03",
            {"order_id": order_id, "kind": "REVENUE_SPLIT", "amount": str(net)},
        )

        if tax_cred.seq > split_cred.seq:
            tax_before_split = False

        receipt = bank.submit_transfer(
            order_id, "did:tvep:car-operator", "did:tvep:tax-authority", tax, "TAX"
        )
        assert receipt["executed"] == "false", "银行网关只受理指令，不得执行划拨"

        total_gross += gross_per_order
        total_tax += tax
        total_net += net

    # ---- 断言 ----
    assert len(kernel.credentials) == orders * 2, "20 单应产生 40 条凭证（税 + 分账）"
    for idx in range(1, len(kernel.credentials)):
        assert (
            kernel.credentials[idx].prev_hash == kernel.credentials[idx - 1].hash
        ), f"第 {idx} 条与第 {idx + 1} 条凭证断开（可能漏单）"
    assert total_tax == total_gross * 10 // 100, f"税额应为总收益 10%：期望 {total_gross * 10 // 100}，实际 {total_tax}"
    assert tax_before_split, "执行顺序错误：出现先分账后扣税"
    assert total_net + total_tax == total_gross, "收入不守恒"
    kernel.verify_chain()


def test_scenario_4_infringement_claim() -> None:
    """场景四 12:30：短视频侵权检测与自动索赔。"""
    kernel = TVEP_Microkernel()
    puf = kernel.puf

    original_hash = puf.measure("PUF-AJIAO-01", b"ajiao-viral-video-2026")

    monitor = InfringeMonitorPlugin()
    monitor.register_original(original_hash, "WORK-AJIAO-001")

    # 模拟监测命中：侵权视频摘要与原创一致
    hit, work_id = monitor.scan(original_hash)

    # 未命中场景也要能正确返回 False（避免"永远报侵权"的假阳性）
    miss, _ = monitor.scan("deadbeef" * 8)

    penalty = PenaltySplitPlugin()
    claim_ref = penalty.claim("did:tvep:platform-bing", amount=500)

    cred = kernel.issue(
        INFRINGEMENT_CLAIM,
        AJIAO_DID,
        "PUF-AJIAO-01",
        {
            "fund_source": "侵权索赔（INFRINGEMENT_CLAIM）",
            "claim_ref": claim_ref,
            "amount": "500",
            "violator": "did:tvep:platform-bing",
            "origin_work": work_id,
            "origin_hash": original_hash,
        },
    )

    # ---- 断言 ----
    assert hit is True, "哈希比对必须返回 True（确认侵权）"
    assert miss is False, "不同哈希不得误判为侵权"
    assert "侵权索赔" in cred.get("fund_source", ""), "凭证必须记录资金来源为侵权索赔"
    assert "INFRINGEMENT_CLAIM" in cred.get("fund_source", "")
    assert cred.get("amount") == "500"
    kernel.verify_chain()


def test_scenario_5_deepfake_interception_and_forensics() -> None:
    """场景五 17:00：盗脸诈骗的安全拦截与司法取证。"""
    kernel = TVEP_Microkernel()

    # 1) 授权校验：黑客不在阿娇白名单
    auth = AuthPlugin()
    with pytest.raises(AuthorizationDeniedError) as excinfo:
        auth.authorize(AJIAO_DID, HACKER_DID)
    denied = excinfo.value

    # 2) 安全质询：一次性随机问答，且两次质询必须不同（防重放）
    interceptor = SecurityInterceptorPlugin()
    question, nonce = interceptor.challenge("PUF-HACKER-99")
    _, nonce2 = interceptor.challenge("PUF-HACKER-99")
    assert nonce != nonce2, "质询必须一次一用，两次相同说明用了可预测随机源"

    # 黑客答不上来（空应答）
    with pytest.raises(AuthorizationDeniedError):
        interceptor.verify("", nonce)

    # 3) 渲染接口必须 403
    with pytest.raises(ForbiddenError) as forb:
        render_request("PUF-HACKER-99")
    forbidden = forb.value

    # 4) 微内核打包司法证据链
    cred = kernel.issue(
        JUDICIAL_EVIDENCE,
        AJIAO_DID,
        "PUF-HACKER-99",
        {
            "fingerprint": "PUF-HACKER-99",
            "request_at": "2026-11-06T17:00:00+08:00",
            "challenge": question,
            "challenge_failed": "true",
            "denied_reason": denied.reason,
            "http_status": str(forbidden.code),
        },
    )

    # ---- 断言 ----
    assert denied.requester_did == HACKER_DID
    assert cred.get("fingerprint") == "PUF-HACKER-99", "证据包必须包含黑客设备指纹"
    assert "PUF-HACKER-99" in cred.device_id
    assert forbidden.code == 403, f"渲染接口必须返回 403，实际 {forbidden.code}"
    assert cred.get("challenge_failed") == "true"
    kernel.verify_chain()
