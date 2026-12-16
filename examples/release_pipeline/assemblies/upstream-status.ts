import { Assembly, Capability, number, string, boolean, record, connect } from "@neuronruntime/sdk";
import { loadProjectConfig } from "../capabilities/project-config.js";

const fetchPublicRepository = Capability("neuron:core:http:public-repository")
  .runtime({ name: "neuron:core:http" })
  .paramsSchema({
    url: string(),
    method: string(),
    headers: record<Record<string, string>>(),
    format: string(),
    timeout: string(),
  })
  .resultSchema({
    status_code: number(),
    body: record<Record<string, unknown>>(),
    content_type: string(),
  });

type ProjectConfig = {
  upstream: {
    url: string;
    method: string;
    headers: Record<string, string>;
    format: string;
    timeout: string;
  };
};
type HttpParams = ProjectConfig["upstream"];
const upstreamToHttp = connect<ProjectConfig, HttpParams>((source) => ({
  url: source.result.upstream.url,
  method: source.result.upstream.method,
  headers: source.result.upstream.headers,
  format: source.result.upstream.format,
  timeout: source.result.upstream.timeout,
}));

const upstreamStatus = Assembly()
  .paramsSchema({})
  .resultSchema({
    http_status: number(),
    body: record<Record<string, unknown>>(),
  })
  .withParams(() =>
    loadProjectConfig
      .withParams({})
      .bind(fetchPublicRepository.withParams(upstreamToHttp)),
  )
  .result({
    http_status: fetchPublicRepository.result.status_code,
    body: fetchPublicRepository.result.body,
  })
  .toManifest();

export default upstreamStatus;
