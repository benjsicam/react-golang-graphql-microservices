import { act, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { SEARCH_MAX_LENGTH } from '../app/limits.constants'
import { ERROR_CODES } from '../graphql/errors'
import { CREATED_AT, comment, otherUser, post } from '../testing/fixtures'
import { failure, mockGraphQL, ok } from '../testing/graphql'
import { renderApp } from '../testing/render'

const highlight = (field: string, ...parts: [string, boolean][]) => ({ field, parts: parts.map(([text, match]) => ({ text, match })) })

/** A page of search results, as the gateway answers it. */
const results = (edges: unknown[], { totalCount = edges.length, hasNextPage = false, endCursor = 'cursor' } = {}) => ({
  search: { totalCount, edges, pageInfo: { endCursor, hasNextPage } }
})

const postResult = {
  cursor: 'c1',
  highlights: [highlight('title', ['Learning ', false], ['OpenSearch', true]), highlight('body', ['A tour of ', false], ['search', true])],
  node: { __typename: 'Post', ...post('p1', { title: 'Learning OpenSearch', body: 'A tour of search' }) }
}

const commentResult = {
  cursor: 'c2',
  highlights: [highlight('text', ['Great ', false], ['search', true], [' intro', false])],
  node: { __typename: 'Comment', ...comment('c1', { text: 'Great search intro' }), post: { id: 'p9', title: 'Search basics' } }
}

const userResult = {
  cursor: 'c3',
  highlights: [highlight('name', ['Rafa ', false], ['Reader', true])],
  node: { __typename: 'User', ...otherUser, createdAt: CREATED_AT }
}

const searchbox = () => screen.getByRole('searchbox', { name: 'Search posts, comments and people' })

describe('search', () => {
  it('finds posts, comments and people, with what matched marked, and loads more', async () => {
    const { callsOf } = mockGraphQL({
      Search: ({ after }) => (after ? ok(results([userResult], { totalCount: 3 })) : ok(results([postResult, commentResult], { totalCount: 3, hasNextPage: true, endCursor: 'c2' })))
    })
    const { user, router } = renderApp('/search')

    expect(screen.getByText(/typos forgiven/)).toBeInTheDocument()

    await user.type(searchbox(), ' search ')
    await user.click(screen.getByRole('button', { name: 'Search' }))

    expect(await screen.findByRole('status')).toHaveTextContent('3 results for “search”')
    expect(router.state.location.search).toBe('?q=search')

    const title = screen.getByRole('link', { name: 'Learning OpenSearch' })
    expect(title).toHaveAttribute('href', '/posts/p1')
    expect(within(title).getByText('OpenSearch').tagName).toBe('MARK')

    const commented = screen.getByRole('link', { name: 'Search basics' }).closest('article') as HTMLElement
    expect(within(commented).getByText('search').tagName).toBe('MARK')
    expect(within(commented).getByRole('link', { name: 'Great search intro' })).toHaveAttribute('href', '/posts/p9')
    expect(within(commented).getByRole('link', { name: otherUser.name })).toHaveAttribute('href', `/users/${otherUser.id}`)

    await user.click(screen.getByRole('button', { name: 'Show more results' }))

    const person = (await screen.findByText('Person')).closest('article') as HTMLElement
    expect(within(person).getByRole('link', { name: otherUser.name })).toHaveAttribute('href', `/users/${otherUser.id}`)
    expect(within(person).getByText('Reader').tagName).toBe('MARK')
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
    expect(callsOf('Search')).toEqual([
      { q: 'search', types: null, sort: 'relevance', first: 10 },
      { q: 'search', types: null, sort: 'relevance', first: 10, after: 'c2' }
    ])
  })

  it('limits the search to kinds of record and orders it by date', async () => {
    const { callsOf } = mockGraphQL({ Search: () => ok(results([])) })
    const { user, router } = renderApp('/search?q=go')

    expect(await screen.findByText('Nothing matches “go”. Try other words, or fewer of them.')).toBeInTheDocument()

    await user.click(screen.getByRole('checkbox', { name: 'Posts' }))
    await user.click(screen.getByRole('checkbox', { name: 'People' }))
    await user.selectOptions(screen.getByRole('combobox', { name: 'Order' }), 'Newest')

    await screen.findByText('Nothing matches “go”. Try other words, or fewer of them.')
    expect(router.state.location.search).toBe('?q=go&type=post%2Cuser&sort=newest')
    expect(callsOf('Search').at(-1)).toEqual({ q: 'go', types: ['post', 'user'], sort: 'newest', first: 10 })
  })

  it('shows the words of the search that Back brings', async () => {
    mockGraphQL({ Search: () => ok(results([])) })
    const { user, router } = renderApp('/search?q=first')

    await screen.findByText('Nothing matches “first”. Try other words, or fewer of them.')
    await user.clear(searchbox())
    await user.type(searchbox(), 'second')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    await screen.findByText('Nothing matches “second”. Try other words, or fewer of them.')

    await act(() => router.navigate(-1))

    expect(await screen.findByText('Nothing matches “first”. Try other words, or fewer of them.')).toBeInTheDocument()
    expect(searchbox()).toHaveValue('first')
  })

  it('keeps a query within the gateway’s limit', () => {
    mockGraphQL()
    renderApp('/search')

    expect(searchbox()).toHaveAttribute('maxLength', String(SEARCH_MAX_LENGTH))
  })

  it('says when search is down', async () => {
    mockGraphQL({ Search: () => failure(ERROR_CODES.SERVICE_UNAVAILABLE, 'Search is unavailable right now. Try again in a moment.') })
    renderApp('/search?q=go')

    expect(await screen.findByRole('alert')).toHaveTextContent('Search is unavailable right now. Try again in a moment.')
  })

  it('shows a draft as one', async () => {
    mockGraphQL({ Search: () => ok(results([{ ...postResult, node: { __typename: 'Post', ...post('p2', { title: 'Plans', published: false }) } }])) })
    renderApp('/search?q=plans')

    expect(await screen.findByText('Draft')).toBeInTheDocument()
  })
})
