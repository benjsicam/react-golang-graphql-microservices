import type { ReactNode } from 'react'
import { Link } from 'react-router'

import { postPath, userPath } from '../app/routes.constants'
import { excerpt } from '../posts/excerpt'
import { DateTime } from '../ui/DateTime'
import { Highlighted } from './Highlighted'
import type { Highlight, SearchItem } from './search.queries'

const highlightOf = (result: SearchItem, field: string): Highlight | undefined => result.highlights.find((highlight) => highlight.field === field)

const Result = ({ result }: { result: SearchItem }) => {
  const { node } = result

  switch (node.__typename) {
    case 'Post':
      return (
        <article>
          <p className="search-result__kind">Post</p>
          <h2 className="post-list__title">
            <Link to={postPath(node.id)}>
              <Highlighted highlight={highlightOf(result, 'title')} fallback={node.title} />
            </Link>
          </h2>
          <p className="byline">
            <Link to={userPath(node.author.id)}>{node.author.name}</Link>, <DateTime value={node.createdAt} />
            {!node.published && <span className="badge">Draft</span>}
          </p>
          <p className="post-list__excerpt">
            <Highlighted highlight={highlightOf(result, 'body')} fallback={excerpt(node.body)} />
          </p>
        </article>
      )
    case 'Comment':
      return (
        <article>
          <p className="search-result__kind">
            Comment on <Link to={postPath(node.post.id)}>{node.post.title}</Link>
          </p>
          <p className="search-result__text">
            <Link to={postPath(node.post.id)}>
              <Highlighted highlight={highlightOf(result, 'text')} fallback={excerpt(node.text)} />
            </Link>
          </p>
          <p className="byline">
            <Link to={userPath(node.author.id)}>{node.author.name}</Link>, <DateTime value={node.createdAt} />
          </p>
        </article>
      )
    case 'User':
      return (
        <article>
          <p className="search-result__kind">Person</p>
          <h2 className="post-list__title">
            <Link to={userPath(node.id)}>
              <Highlighted highlight={highlightOf(result, 'name')} fallback={node.name} />
            </Link>
          </h2>
          <p className="byline">
            Joined <DateTime value={node.createdAt} />
          </p>
        </article>
      )
  }
}

export const SearchResultList = ({ results, empty }: { results: SearchItem[]; empty: ReactNode }) => {
  if (results.length === 0) return <div className="empty">{empty}</div>

  return (
    <ol className="post-list">
      {results.map((result) => (
        <li key={result.id} className="post-list__item">
          <Result result={result} />
        </li>
      ))}
    </ol>
  )
}
