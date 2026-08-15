// 服务商元数据:类型文案 / 内置 Region 列表 / 表单校验规则与表单值类型。
// 纯数据模块,供服务商管理页与其表单弹窗复用。
import type { BucketConfig, ProviderConfig, ProviderType } from "../api/client";

export const PROVIDER_META: Record<ProviderType, { label: string; color: string; hint: string }> = {
  qiniu: { label: "七牛云 Kodo", color: "blue", hint: "AK/SK 与存储区域(z0/z1/z2...)在七牛云控制台获取" },
  aliyun: { label: "阿里云 OSS", color: "red", hint: "AK/SK 与 Region(如 oss-cn-hangzhou)在阿里云控制台获取" },
  tencent: { label: "腾讯云 COS", color: "green", hint: "SecretId/SecretKey 与 Region(如 ap-guangzhou)在腾讯云控制台获取" },
  memory: { label: "内存存储", color: "default", hint: "本地测试用,数据仅存内存,无需任何凭证" },
};

export const PROVIDER_TYPES: ProviderType[] = ["qiniu", "aliyun", "tencent", "memory"];
export const NAME_RULE = { pattern: /^[a-zA-Z0-9._-]{1,128}$/, message: "仅支持字母、数字、点、横线、下划线" };

// 各云厂商内置 Region 列表,选择时按服务商类型预置;同时允许自由输入
// 以兼容控制台新增的区域或自定义 Endpoint。
export const REGION_OPTIONS: Record<Exclude<ProviderType, "memory">, { value: string; label: string }[]> = {
  qiniu: [
    { value: "z0", label: "华东-浙江 (z0)" },
    { value: "cn-east-2", label: "华东-浙江2 (cn-east-2)" },
    { value: "z1", label: "华北-河北 (z1)" },
    { value: "z2", label: "华南-广东 (z2)" },
    { value: "na0", label: "北美 (na0)" },
    { value: "as0", label: "亚太-新加坡 (as0)" },
  ],
  aliyun: [
    { value: "oss-cn-hangzhou", label: "华东1(杭州) oss-cn-hangzhou" },
    { value: "oss-cn-shanghai", label: "华东2(上海) oss-cn-shanghai" },
    { value: "oss-cn-qingdao", label: "华北1(青岛) oss-cn-qingdao" },
    { value: "oss-cn-beijing", label: "华北2(北京) oss-cn-beijing" },
    { value: "oss-cn-zhangjiakou", label: "华北3(张家口) oss-cn-zhangjiakou" },
    { value: "oss-cn-huhehaote", label: "华北5(呼和浩特) oss-cn-huhehaote" },
    { value: "oss-cn-wulanchabu", label: "华北6(乌兰察布) oss-cn-wulanchabu" },
    { value: "oss-cn-shenzhen", label: "华南1(深圳) oss-cn-shenzhen" },
    { value: "oss-cn-heyuan", label: "华南2(河源) oss-cn-heyuan" },
    { value: "oss-cn-guangzhou", label: "华南3(广州) oss-cn-guangzhou" },
    { value: "oss-cn-chengdu", label: "西南1(成都) oss-cn-chengdu" },
    { value: "oss-cn-hongkong", label: "中国香港 oss-cn-hongkong" },
    { value: "oss-us-west-1", label: "美西1(硅谷) oss-us-west-1" },
    { value: "oss-us-east-1", label: "美东1(弗吉尼亚) oss-us-east-1" },
    { value: "oss-ap-southeast-1", label: "亚太东南1(新加坡) oss-ap-southeast-1" },
    { value: "oss-ap-southeast-2", label: "亚太东南2(悉尼) oss-ap-southeast-2" },
    { value: "oss-ap-southeast-3", label: "亚太东南3(吉隆坡) oss-ap-southeast-3" },
    { value: "oss-ap-southeast-5", label: "亚太东南5(雅加达) oss-ap-southeast-5" },
    { value: "oss-ap-northeast-1", label: "亚太东北1(东京) oss-ap-northeast-1" },
    { value: "oss-ap-northeast-2", label: "亚太东北2(首尔) oss-ap-northeast-2" },
    { value: "oss-ap-south-1", label: "亚太南部1(孟买) oss-ap-south-1" },
    { value: "oss-eu-central-1", label: "欧洲中部1(法兰克福) oss-eu-central-1" },
    { value: "oss-eu-west-1", label: "欧洲西部1(伦敦) oss-eu-west-1" },
    { value: "oss-me-east-1", label: "中东东部1(迪拜) oss-me-east-1" },
  ],
  tencent: [
    { value: "ap-guangzhou", label: "广州 ap-guangzhou" },
    { value: "ap-shenzhen-foshan", label: "深圳/佛山 ap-shenzhen-foshan" },
    { value: "ap-beijing", label: "北京 ap-beijing" },
    { value: "ap-shanghai", label: "上海 ap-shanghai" },
    { value: "ap-nanjing", label: "南京 ap-nanjing" },
    { value: "ap-chengdu", label: "成都 ap-chengdu" },
    { value: "ap-chongqing", label: "重庆 ap-chongqing" },
    { value: "ap-hongkong", label: "香港 ap-hongkong" },
    { value: "ap-singapore", label: "新加坡 ap-singapore" },
    { value: "ap-tokyo", label: "东京 ap-tokyo" },
    { value: "ap-seoul", label: "首尔 ap-seoul" },
    { value: "ap-bangkok", label: "曼谷 ap-bangkok" },
    { value: "ap-mumbai", label: "孟买 ap-mumbai" },
    { value: "ap-jakarta", label: "雅加达 ap-jakarta" },
    { value: "na-siliconvalley", label: "硅谷 na-siliconvalley" },
    { value: "na-ashburn", label: "弗吉尼亚 na-ashburn" },
    { value: "na-toronto", label: "多伦多 na-toronto" },
    { value: "eu-frankfurt", label: "法兰克福 eu-frankfurt" },
    { value: "eu-moscow", label: "莫斯科 eu-moscow" },
  ],
};

export const REGION_PLACEHOLDER: Record<Exclude<ProviderType, "memory">, string> = {
  qiniu: "留空自动探测,或从列表选择",
  aliyun: "必填,从列表选择(例如 oss-cn-hangzhou)",
  tencent: "必填,从列表选择(例如 ap-guangzhou)",
};

export interface ProviderFormValues {
  name?: string;
  type: ProviderType;
  access_key?: string;
  secret_key?: string;
  secret_id?: string;
  region_id?: string;
  use_https?: boolean;
  internal?: boolean;
  endpoint?: string;
  custom_domain?: string;
}

export interface BucketFormValues {
  name: string;
  remote_name?: string;
  domain?: string;
  private?: boolean;
  allowed_referers?: string[];
}

export interface ProviderRow extends ProviderConfig {
  name: string;
  buckets: BucketConfig[];
}
