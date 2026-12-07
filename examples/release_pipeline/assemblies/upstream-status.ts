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
    body: record({
      full_name: string(),
      html_url: string(),
      description: string().nullable(),
      stargazers_count: number(),
      open_issues_count: number(),
      archived: boolean(),
    }),
    content_type: string(),
  });

type UpstreamConfig = {
  url: string;
  method: string;
  headers: Record<string, string>;
  format: string;
  timeout: string;
};
type HttpParams = UpstreamConfig;
const upstreamToHttp = connect<UpstreamConfig, HttpParams>((source) => ({
  url: source.result.url,
  method: source.result.method,
  headers: source.result.headers,
  format: source.result.format,
  timeout: source.result.timeout,
}));

const upstreamStatus = Assembly()
  .paramsSchema({})
  .resultSchema({
    http_status: number(),
    repository: string(),
    repository_url: string(),
    description: string().nullable(),
    stars: number(),
    open_issues: number(),
    archived: boolean(),
  })
  .withParams(() =>
    loadProjectConfig
      .withParams({})
      .bind(fetchPublicRepository.withParams(upstreamToHttp)),
  )
  .result({
    http_status: fetchPublicRepository.result.status_code,
    repository: fetchPublicRepository.result.body.full_name,
    repository_url: fetchPublicRepository.result.body.html_url,
    description: fetchPublicRepository.result.body.description,
    stars: fetchPublicRepository.result.body.stargazers_count,
    open_issues: fetchPublicRepository.result.body.open_issues_count,
    archived: fetchPublicRepository.result.body.archived,
  })
  .toManifest();

export default upstreamStatus;
