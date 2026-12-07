import { Assembly, Capability, number, string, boolean, record } from "@neuronruntime/sdk";

const preparePublicRequest = Capability("release:upstream-request")
  .runtime({ name: "release:upstream-request", version: "1.0.0" })
  .paramsSchema({})
  .resultSchema({
    url: string(),
    method: string(),
    headers: record<Record<string, string>>(),
    format: string(),
    timeout: string(),
  });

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
    preparePublicRequest.withParams({}).bind(
      fetchPublicRepository.withParams({
        url: preparePublicRequest.result.url,
        method: preparePublicRequest.result.method,
        headers: preparePublicRequest.result.headers,
        format: preparePublicRequest.result.format,
        timeout: preparePublicRequest.result.timeout,
      }),
    ),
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
