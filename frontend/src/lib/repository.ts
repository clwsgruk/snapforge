export const repositoryName = (repository: string): string => repository.split("/").at(-1) ?? repository;
