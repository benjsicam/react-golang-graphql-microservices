import { infiniteQueryOptions } from '@tanstack/react-query'

import { request } from '../graphql/client'
import { nextCursor, type Page } from '../graphql/connections'
import type { SearchQuery, SearchSort, SearchType } from '../graphql/generated/graphql'
import { SEARCH } from './search.operations'

export type { SearchSort, SearchType }

type SearchEdge = SearchQuery['search']['edges'][number]

/** A field of a result, around the parts that match the search. */
export type Highlight = SearchEdge['highlights'][number]

/** A search: its words, the kinds of record it is limited to (none: every kind), and the order of the results. */
export interface SearchFilters {
  q: string
  types: SearchType[]
  sort: SearchSort
}

/** A result, with the id the lists key it by: its type and its record's id. */
export type SearchItem = SearchEdge & { id: string }

/** A page of results, and how many there are in all. */
export interface SearchResults extends Page<SearchItem> {
  totalCount: number
}

/** How many results a page loads. */
export const SEARCH_PAGE_SIZE = 10

export const SEARCH_QUERY_KEYS = {
  results: (filters: SearchFilters) => ['search', filters] as const
}

const fetchSearch = async ({ q, types, sort }: SearchFilters, after?: string): Promise<SearchResults> => {
  const { search } = await request(SEARCH, { q, types: types.length > 0 ? types : null, sort, first: SEARCH_PAGE_SIZE, after })

  return {
    nodes: search.edges.map((edge) => ({ ...edge, id: `${edge.node.__typename}:${edge.node.id}` })),
    pageInfo: search.pageInfo,
    totalCount: search.totalCount
  }
}

/** The results of a search, a page at a time; nothing is asked before there are words to search. */
export const searchQuery = (filters: SearchFilters) =>
  infiniteQueryOptions({
    queryKey: SEARCH_QUERY_KEYS.results(filters),
    queryFn: ({ pageParam }) => fetchSearch(filters, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: nextCursor,
    enabled: filters.q !== ''
  })
